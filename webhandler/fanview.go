package webhandler

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

// Game times are typed and shown as plain clock times in the server's own zone, which in a container
// is usually UTC. Env.Zone names the zone the fields are really in, without changing stored times.
// ponytail: one zone for the whole site; make it a tournament column if events span zones.

// now is the clock at the fields, comparable with Game.Start.
func (me *Env) now() time.Time {
	n := time.Now()
	if me.Zone == nil {
		return n
	}
	n = n.In(me.Zone)
	return time.Date(n.Year(), n.Month(), n.Day(), n.Hour(), n.Minute(), n.Second(), 0, time.Local)
}

// icsTime formats a stored game time for a calendar. With no known zone it stays a plain clock time,
// which calendars show unchanged, rather than claiming to be UTC.
func (me *Env) icsTime(t time.Time) string {
	zone := me.Zone
	if zone == nil {
		if name, _ := time.Now().Zone(); name == "UTC" {
			return t.Format("20060102T150405")
		}
		zone = time.Local
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, zone).UTC().Format("20060102T150405Z")
}

type liveEntry struct {
	at      time.Time
	version string
}

const liveTTL = 15 * time.Second

// liveVersion changes whenever a tournament's games or scores do. Every open page polls it, so it is
// kept for a few seconds. Read it before the games a page shows, so the page is never older than it.
func (me *Env) liveVersion(tid int) string {
	me.liveMu.Lock() // ponytail: one lock, held during the query so a crowd causes one read
	defer me.liveMu.Unlock()
	if e, ok := me.live[tid]; ok && time.Since(e.at) < liveTTL {
		return e.version
	}
	games := me.DB.AllGames(tid)
	slices.SortFunc(games, func(a, b mydb.Game) int { return a.ID - b.ID })
	v := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%v", games)))[:16]
	if me.live == nil {
		me.live = map[int]liveEntry{}
	}
	me.live[tid] = liveEntry{time.Now(), v}
	return v
}

// Live answers the pages' "has anything changed?" poll.
func (me *Env) Live(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, me.liveVersion(t.ID))
}

// teamFromRoute loads the team in the URL, which must belong to the tournament in the URL.
func (me *Env) teamFromRoute(w http.ResponseWriter, r *http.Request, ps httprouter.Params) (mydb.Tournament, mydb.Team, bool) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return t, mydb.Team{}, false
	}
	id, err := strconv.Atoi(ps.ByName("teamid"))
	if err != nil {
		http.Error(w, "Bad Team ID", http.StatusBadRequest)
		return t, mydb.Team{}, false
	}
	team := me.DB.ReturnTeamByID(id)
	if team.ID == 0 || team.TournamentID != t.ID {
		http.Error(w, "Team not found", http.StatusNotFound)
		return t, mydb.Team{}, false
	}
	return t, team, true
}

// fanGame is a game with what a visitor needs to get to it.
type fanGame struct {
	mydb.Game
	Address    string
	Directions string
}

// tournamentPlaces maps field names to the tournament's own fields, then the site-wide ones. Another
// tournament's "Field 1" is never used: it would send people to the wrong park.
func (me *Env) tournamentPlaces(tid int) map[string]mydb.Location {
	out := map[string]mydb.Location{}
	for _, l := range me.DB.GetLocations() {
		if key := fieldKey(l.Name); l.TournamentID == tid || (l.TournamentID == 0 && out[key].ID == 0) {
			out[key] = l
		}
	}
	return out
}

func directionsURL(l mydb.Location) string {
	dest := l.Address
	if l.Latitude != 0 || l.Longitude != 0 {
		dest = fmt.Sprintf("%g,%g", l.Latitude, l.Longitude)
	}
	if dest == "" {
		return ""
	}
	return "https://www.google.com/maps/dir/?" + url.Values{"api": {"1"}, "destination": {dest}}.Encode()
}

// byStart puts games in playing order, with unscheduled ones last.
func byStart(a, b mydb.Game) int {
	if a.Start.IsZero() != b.Start.IsZero() {
		if a.Start.IsZero() {
			return 1
		}
		return -1
	}
	return cmp.Or(a.Start.Compare(b.Start), a.ID-b.ID)
}

// teamCard is a team at a glance: standing, next game and latest result.
type teamCard struct {
	Tournament  mydb.Tournament
	Team        mydb.Team // with its win/loss record
	LiveVersion string
	Rank, Of    int // 0 before the team has a result
	Ties        int
	Next        *fanGame
	Playing     bool // Next has started
	Last        *mydb.Game
	Games       []fanGame
	WebcalURL   template.URL // webcal: is not a scheme html/template allows by itself
	GoogleURL   string
}

func (me *Env) teamCard(r *http.Request, t mydb.Tournament, team mydb.Team) teamCard {
	c := teamCard{Tournament: t, Team: team, LiveVersion: me.liveVersion(t.ID)}
	c.WebcalURL, c.GoogleURL = me.feedLinks(r, fmt.Sprintf("/tournaments/%d/teams/%d/calendar.ics", t.ID, team.ID))

	table := me.SortTeams(me.DB.ReturnTeamsByDivisionIDWithStats(team.Division.ID), team.Division.RankingCriteria)
	for i, row := range table {
		if row.ID != team.ID {
			continue
		}
		c.Team.Wins, c.Team.Losses = row.Wins, row.Losses
		if played := me.DB.GamesPlayedByTeam(team.ID); played > 0 {
			c.Rank, c.Of, c.Ties = i+1, len(table), played-row.Wins-row.Losses
		}
	}

	places, now := me.tournamentPlaces(t.ID), me.now()
	games := me.DB.AllGamesByTeam(team.ID)
	slices.SortFunc(games, byStart)
	for i, g := range games {
		l := places[fieldKey(g.Location)]
		fg := fanGame{Game: g, Address: l.Address, Directions: directionsURL(l)}
		c.Games = append(c.Games, fg)
		switch {
		case g.Scored:
			c.Last = &games[i]
		case c.Next == nil && !g.Off() && !g.Start.IsZero() && gameSpan(g).end.After(now):
			c.Next, c.Playing = &fg, !g.Start.After(now)
		}
	}
	return c
}

// MyTeams shows every team the user coaches or follows.
func (me *Env) MyTeams(w http.ResponseWriter, r *http.Request, _ httprouter.Params) {
	user := userFromContext(r.Context())
	if !user.LoggedIn() {
		http.Redirect(w, r, "/login?next=/my-teams", http.StatusSeeOther)
		return
	}
	var ids []int
	for _, role := range user.Roles {
		if role.Role == "coach" {
			ids = append(ids, role.TeamID)
		}
	}
	for _, f := range me.DB.UserFollows(user.ID) {
		if f.Kind == "team" {
			ids = append(ids, f.TargetID)
		}
	}
	slices.Sort(ids)
	data := myTeamsData{baseData: newBase(r)}
	for _, id := range slices.Compact(ids) {
		team := me.DB.ReturnTeamByID(id)
		t := me.DB.ReturnTournamentByID(team.TournamentID)
		if team.ID == 0 || t.ID == 0 || t.Status == "draft" {
			continue
		}
		data.Cards = append(data.Cards, me.teamCard(r, t, team))
	}
	// Soonest next game first, then teams with none, latest tournament first.
	slices.SortStableFunc(data.Cards, func(a, b teamCard) int {
		switch {
		case a.Next != nil && b.Next != nil:
			return a.Next.Start.Compare(b.Next.Start)
		case a.Next != nil:
			return -1
		case b.Next != nil:
			return 1
		}
		return b.Tournament.StartDate.Compare(a.Tournament.StartDate)
	})
	me.render(w, "myTeams", data)
}

func (me *Env) siteURL(r *http.Request) string {
	if base := strings.TrimRight(me.BaseURL, "/"); base != "" {
		return base
	}
	return "http://" + r.Host
}

// feedLinks returns the subscribe links for a calendar path.
func (me *Env) feedLinks(r *http.Request, path string) (webcal template.URL, google string) {
	_, host, _ := strings.Cut(me.siteURL(r), "://")
	feed := "webcal://" + host + path
	return template.URL(feed), "https://calendar.google.com/calendar/r?" + url.Values{"cid": {feed}}.Encode()
}

// TeamCalendar is a team's schedule as a calendar feed.
func (me *Env) TeamCalendar(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	if t, team, ok := me.teamFromRoute(w, r, ps); ok {
		me.writeICS(w, r, t, team.Name+" - "+t.Name, me.DB.AllGamesByTeam(team.ID))
	}
}

// TournamentCalendar is the whole tournament's schedule as a calendar feed.
func (me *Env) TournamentCalendar(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	if t, ok := me.tournamentFromRoute(w, r, ps); ok {
		me.writeICS(w, r, t, t.Name, me.DB.AllGames(t.ID))
	}
}

var icsEscape = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r", "", "\n", `\n`)

// icsLine writes one property, folded so no line passes the format's 75-byte limit.
func icsLine(b *strings.Builder, name, value string) {
	n := 0
	for _, c := range name + ":" + value {
		size := len(string(c))
		if n+size > 75 {
			b.WriteString("\r\n ")
			n = 1
		}
		b.WriteRune(c)
		n += size
	}
	b.WriteString("\r\n")
}

func (me *Env) writeICS(w http.ResponseWriter, r *http.Request, t mydb.Tournament, name string, games []mydb.Game) {
	base := me.siteURL(r)
	_, host, _ := strings.Cut(base, "://")
	places := me.tournamentPlaces(t.ID)
	slices.SortFunc(games, byStart)
	stamp := time.Now().UTC().Format("20060102T150405Z")

	var b strings.Builder
	line := func(name, value string) { icsLine(&b, name, value) }
	line("BEGIN", "VCALENDAR")
	line("VERSION", "2.0")
	line("PRODID", "-//TourneyWeb//Schedule//EN")
	line("CALSCALE", "GREGORIAN")
	line("METHOD", "PUBLISH")
	line("X-WR-CALNAME", icsEscape.Replace(name))
	line("REFRESH-INTERVAL;VALUE=DURATION", "PT1H")
	line("X-PUBLISHED-TTL", "PT1H")
	for _, g := range games {
		if g.Start.IsZero() {
			continue
		}
		title, status := g.HomeTeam.Name+" vs "+g.AwayTeam.Name, "CONFIRMED"
		switch {
		case g.PlayStatus == mydb.Cancelled:
			title, status = "CANCELLED: "+title, "CANCELLED"
		case g.PlayStatus == mydb.Postponed:
			title, status = "POSTPONED: "+title, "TENTATIVE"
		case g.Scored:
			title = fmt.Sprintf("%s %d, %s %d", g.HomeTeam.Name, g.HomeScore, g.AwayTeam.Name, g.AwayScore)
		}
		where := g.Location
		if a := places[fieldKey(g.Location)].Address; a != "" {
			where += ", " + a
		}
		line("BEGIN", "VEVENT")
		line("UID", fmt.Sprintf("game-%d@%s", g.ID, host))
		line("DTSTAMP", stamp)
		line("DTSTART", me.icsTime(g.Start))
		line("DTEND", me.icsTime(gameSpan(g).end))
		line("SUMMARY", icsEscape.Replace(title))
		if where != "" {
			line("LOCATION", icsEscape.Replace(where))
		}
		line("DESCRIPTION", icsEscape.Replace(g.Division.Name+"\n"+fmt.Sprintf("%s/tournaments/%d/games", base, t.ID)))
		line("STATUS", status)
		line("END", "VEVENT")
	}
	line("END", "VCALENDAR")
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="schedule.ics"`)
	fmt.Fprint(w, b.String())
}

type printDay struct {
	Label string
	Games []mydb.Game
}

type printData struct {
	baseData
	Divisions          []mydb.Division
	Teams              []mydb.Team
	Fields             []string
	DivisionID, TeamID int
	Field, Title       string
	Days               []printDay
	Printed, Site      string
}

// PrintSchedule is a plain day-by-day schedule, optionally for one division, team or field.
func (me *Env) PrintSchedule(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	q := r.URL.Query()
	d := printData{baseData: newBaseWithTournament(r, t), Divisions: me.DB.ReturnDivisions(t.ID), Teams: me.DB.ReturnTeamsByTournamentID(t.ID), Field: q.Get("field")}
	d.DivisionID, _ = strconv.Atoi(q.Get("division"))
	d.TeamID, _ = strconv.Atoi(q.Get("team"))
	var title []string
	for _, x := range d.Divisions {
		if x.ID == d.DivisionID {
			title = append(title, x.Name)
		}
	}
	for _, x := range d.Teams {
		if x.ID == d.TeamID {
			title = append(title, x.Name)
		}
	}
	if d.Field != "" {
		title = append(title, d.Field)
	}
	d.Title = strings.Join(title, ", ")

	games := me.DB.AllGames(t.ID)
	slices.SortFunc(games, byStart)
	for _, g := range games {
		if g.Location != "" && !slices.Contains(d.Fields, g.Location) {
			d.Fields = append(d.Fields, g.Location)
		}
		if (d.DivisionID != 0 && g.Division.ID != d.DivisionID) ||
			(d.TeamID != 0 && g.HomeTeam.ID != d.TeamID && g.AwayTeam.ID != d.TeamID) ||
			(d.Field != "" && g.Location != d.Field) {
			continue
		}
		label := "Time to be announced"
		if !g.Start.IsZero() {
			label = g.Start.Format("Monday, January 2, 2006")
		}
		if n := len(d.Days); n == 0 || d.Days[n-1].Label != label {
			d.Days = append(d.Days, printDay{Label: label})
		}
		day := &d.Days[len(d.Days)-1]
		day.Games = append(day.Games, g)
	}
	slices.Sort(d.Fields)
	d.Printed = me.now().Format("Jan 2, 3:04 PM")
	d.Site = fmt.Sprintf("%s/tournaments/%d", me.siteURL(r), t.ID)
	me.render(w, "printSchedule", d)
}
