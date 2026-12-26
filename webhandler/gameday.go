package webhandler

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

const dayFormat = "2006-01-02"

type gameDayData struct {
	baseData
	Days   []gameDayOption
	Fields []string
	Day    string
	Field  string
	Games  []mydb.Game
	Notice string
}

type gameDayOption struct{ Value, Label string }

// gameDayActions maps each button to the notice subject and the word used in the result line.
var gameDayActions = map[string]struct{ Subject, Done string }{
	"postpone": {"Game postponed", "postponed"},
	"cancel":   {"Game cancelled", "cancelled"},
	"restore":  {"Game back on", "put back on the schedule"},
	"shift":    {"Game rescheduled", "moved"},
}

// ManageGameDay lists one day's games so a director can postpone, cancel, restore or shift them in bulk.
func (me *Env) ManageGameDay(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		me.applyGameDay(w, r, t)
		return
	}
	q := r.URL.Query()
	data := gameDayData{baseData: newBaseWithTournament(r, t), Day: q.Get("day"), Field: q.Get("field")}
	games := me.DB.AllGames(t.ID)
	sort.SliceStable(games, func(i, j int) bool { return games[i].Start.Before(games[j].Start) })
	seenDay, seenField := map[string]bool{}, map[string]bool{}
	today := time.Now().Format(dayFormat)
	next := ""
	for _, g := range games {
		if g.Start.IsZero() {
			continue
		}
		day := g.Start.Format(dayFormat)
		if !seenDay[day] {
			seenDay[day] = true
			data.Days = append(data.Days, gameDayOption{day, g.Start.Format("Mon, Jan 2, 2006")})
			if next == "" && day >= today {
				next = day
			}
		}
		if g.Location != "" && !seenField[g.Location] {
			seenField[g.Location] = true
			data.Fields = append(data.Fields, g.Location)
		}
	}
	sort.Strings(data.Fields)
	if !seenDay[data.Day] {
		data.Day = next // today, or the next day with games
		if next == "" && len(data.Days) > 0 {
			data.Day = data.Days[len(data.Days)-1].Value
		}
	}
	for _, g := range games {
		if !g.Start.IsZero() && g.Start.Format(dayFormat) == data.Day && (data.Field == "" || g.Location == data.Field) {
			data.Games = append(data.Games, g)
		}
	}
	if a, ok := gameDayActions[q.Get("did")]; ok {
		n, _ := strconv.Atoi(q.Get("n"))
		data.Notice = fmt.Sprintf("%d game%s %s.", n, plural(n), a.Done)
		if n > 0 && t.Status != "draft" {
			data.Notice += " Coaches, followers and assigned umpires were notified."
		}
		if s, _ := strconv.Atoi(q.Get("skipped")); s > 0 {
			data.Notice += fmt.Sprintf(" %d skipped (already scored, or no change needed).", s)
		}
	}
	me.render(w, "gameDay", data)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (me *Env) applyGameDay(w http.ResponseWriter, r *http.Request, t mydb.Tournament) {
	r.ParseForm()
	action := r.PostForm.Get("action")
	act, ok := gameDayActions[action]
	if !ok {
		http.Error(w, "Unknown action", http.StatusBadRequest)
		return
	}
	var shift time.Duration
	if action == "shift" {
		n, err := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("minutes")))
		if err != nil || n == 0 || n < -1440 || n > 1440 {
			me.renderError(w, r, http.StatusBadRequest, "Nothing changed", "Enter how many minutes to move the games, from -1440 to 1440.")
			return
		}
		shift = time.Duration(n) * time.Minute
	}
	picked := map[int]bool{}
	for _, v := range r.PostForm["game"] {
		if id, err := strconv.Atoi(v); err == nil {
			picked[id] = true
		}
	}
	if len(picked) == 0 {
		me.renderError(w, r, http.StatusBadRequest, "Nothing changed", "Choose at least one game.")
		return
	}

	me.scheduleMu.Lock()
	defer me.scheduleMu.Unlock()
	me.scoreMu.Lock() // a score arriving meanwhile must not be hidden behind "cancelled"
	defer me.scoreMu.Unlock()

	// after is the whole schedule as it would be; only changed games are written.
	after := me.DB.AllGames(t.ID)
	before := map[int]mydb.Game{}
	var changed, others []mydb.Game
	for i, g := range after {
		if !picked[g.ID] || g.Scored {
			others = append(others, g)
			continue
		}
		switch action {
		case "postpone":
			after[i].PlayStatus = mydb.Postponed
		case "cancel":
			after[i].PlayStatus = mydb.Cancelled
		case "restore":
			after[i].PlayStatus = ""
		case "shift":
			if g.Off() || g.Start.IsZero() {
				others = append(others, g)
				continue
			}
			after[i].Start = g.Start.Add(shift)
		}
		if after[i].PlayStatus == g.PlayStatus && after[i].Start.Equal(g.Start) {
			others = append(others, g)
			continue
		}
		before[g.ID] = g
		changed = append(changed, after[i])
	}
	sort.SliceStable(changed, func(i, j int) bool { return changed[i].Start.Before(changed[j].Start) })

	if (action == "restore" || action == "shift") && r.PostForm.Get("confirm_conflicts") == "" {
		against := others // games shifted together keep their distance
		if action == "restore" {
			against = after
		}
		if c := me.changeConflicts(changed, against); len(c) > 0 {
			me.showConflicts(w, r, t, c)
			return
		}
	}

	var notes, crewNotes []gameNote
	for _, g := range changed {
		if action == "shift" {
			me.DB.UpdateGame(g.ID, g.Division.ID, g.HomeTeam.ID, g.AwayTeam.ID, g.Location, g.Start, g.Umpire)
			notes = append(notes, movedNote(before[g.ID], g))
		} else {
			me.DB.SetGamePlayStatus(g.ID, g.PlayStatus)
			notes = append(notes, gameNote{g, gameLine(g)})
		}
		if action == "shift" || action == "restore" {
			me.DB.ResetUmpireSlotsPending(g.ID)
			me.DB.ResetRoleSlotsPending(g.ID)
		}
	}
	crewNotes = notes
	subject := act.Subject
	if len(changed) > 1 {
		subject = strings.Replace(subject, "Game ", "Games ", 1)
	}
	intro := ""
	if reason := clip(r.PostForm.Get("reason"), 300); reason != "" {
		intro = reason + "\n"
	}
	me.notifyTeams(t, subject, intro, notes, userFromContext(r.Context()).ID)
	if action == "shift" || action == "restore" {
		me.notifyCrew(subject+" — please re-confirm", intro, crewNotes)
	} else {
		me.notifyCrew(subject, intro, crewNotes)
	}

	q := url.Values{"did": {action}, "n": {strconv.Itoa(len(changed))}, "skipped": {strconv.Itoa(len(picked) - len(changed))},
		"day": {r.PostForm.Get("day")}, "field": {r.PostForm.Get("field")}}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/gameday?%s", t.ID, q.Encode()), http.StatusSeeOther)
}

// changeConflicts lists field, team and crew clashes between changed games and the given schedule.
func (me *Env) changeConflicts(changed, against []mydb.Game) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	crews := map[int]map[int]string{}
	crew := func(id int) map[int]string {
		if crews[id] == nil {
			crews[id] = me.crew(id)
		}
		return crews[id]
	}
	for _, g := range changed {
		for _, c := range gameConflicts(against, g.HomeTeam.ID, g.AwayTeam.ID, g.Location, g.Start, gameLength(g.Division), g.ID) {
			add(c)
		}
		if g.Start.IsZero() {
			continue
		}
		for _, o := range against {
			if o.ID == g.ID || o.Off() || o.Start.IsZero() || !mydb.UmpireWindowsOverlap(g.Start, o.Start) {
				continue
			}
			for id, name := range crew(g.ID) {
				if _, both := crew(o.ID)[id]; both {
					add(fmt.Sprintf("%s is also assigned to: %s.", name, gameLine(o)))
				}
			}
		}
	}
	return out
}

// clip trims s and limits it to n characters.
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

type messageData struct {
	baseData
	Divisions []mydb.Division
	Sent      string
}

// ManageMessage sends one message to a tournament's or a division's coaches, and optionally to
// followers, assigned crew and the public news page.
func (me *Env) ManageMessage(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	divisions := me.DB.ReturnDivisions(t.ID)
	if r.Method != http.MethodPost {
		data := messageData{baseData: newBaseWithTournament(r, t), Divisions: divisions}
		if n, err := strconv.Atoi(r.URL.Query().Get("sent")); err == nil {
			people := "people"
			if n == 1 {
				people = "person"
			}
			data.Sent = fmt.Sprintf("Message sent to %d %s.", n, people)
		}
		me.render(w, "manageMessage", data)
		return
	}
	if t.Status == "draft" {
		me.renderError(w, r, http.StatusConflict, "Message not sent", "Publish the tournament before messaging teams.")
		return
	}
	subject := clip(strings.Join(strings.Fields(r.FormValue("subject")), " "), 120)
	body := clip(strings.ReplaceAll(r.FormValue("body"), "\r\n", "\n"), 2000)
	if subject == "" || body == "" {
		me.renderError(w, r, http.StatusBadRequest, "Message not sent", "Enter a subject and a message.")
		return
	}
	did, _ := strconv.Atoi(r.FormValue("division"))
	inScope := map[int]bool{} // divisions
	for _, d := range divisions {
		if did == 0 || d.ID == did {
			inScope[d.ID] = true
		}
	}
	if did != 0 && len(inScope) == 0 {
		http.Error(w, "Division does not belong to this tournament", http.StatusBadRequest)
		return
	}
	teams := map[int]mydb.Team{}
	for _, tm := range me.DB.ReturnTeamsByTournamentID(t.ID) {
		if inScope[tm.Division.ID] {
			teams[tm.ID] = tm
		}
	}

	sender := userFromContext(r.Context()).ID
	to := map[int]string{} // user -> extra text (the unfollow link)
	if r.FormValue("followers") != "" {
		for _, tm := range teams {
			// With one team on both sides this returns followers of the team or its division.
			for id, f := range me.DB.GameFollowers(mydb.Game{TournamentID: t.ID, Division: tm.Division, HomeTeam: tm, AwayTeam: tm}) {
				if !me.DB.MutesFollowAlerts(id) {
					to[id] = ""
					if u := me.unfollowLink(id, f); u != "" {
						to[id] = "\nStop these alerts: " + u
					}
				}
			}
		}
	}
	if r.FormValue("crew") != "" {
		for _, g := range me.DB.AllGames(t.ID) {
			if inScope[g.Division.ID] && !g.Off() && !g.Scored {
				for id := range me.crew(g.ID) {
					to[id] = ""
				}
			}
		}
	}
	for _, role := range me.DB.GetRolesForTournament(t.ID) {
		if role.Role == "coach" && teams[role.TeamID].ID != 0 {
			to[role.UserID] = ""
		}
	}
	delete(to, sender)
	link := fmt.Sprintf("/tournaments/%d", t.ID)
	for id, extra := range to {
		me.notifyUser(id, t.Name+": "+subject, body+extra, link)
	}
	if r.FormValue("news") != "" {
		me.DB.AddNews(t.ID, subject, "<p>"+strings.ReplaceAll(html.EscapeString(body), "\n", "<br>")+"</p>", sender)
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/message?sent=%d", t.ID, len(to)), http.StatusSeeOther)
}
