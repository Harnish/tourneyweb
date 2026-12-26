package webhandler

import (
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/gorilla/csrf"
	"github.com/julienschmidt/httprouter"
)

const (
	dateTimeLocal   = "2006-01-02T15:04"
	maxScheduleDays = 366
	maxScheduleGame = 2000 // games accepted in one confirmation
)

// span is a block of time a field or team is busy.
type span struct{ start, end time.Time }

func (s span) overlaps(start, end time.Time) bool {
	return s.start.Before(end) && start.Before(s.end)
}

func gameLength(d mydb.Division) time.Duration {
	return time.Duration(mydb.ClampGameMinutes(d.GameMinutes)) * time.Minute
}

func gameSpan(g mydb.Game) span { return span{g.Start, g.Start.Add(gameLength(g.Division))} }

// fieldKey makes field names comparable; "" means no field chosen, which never clashes.
func fieldKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// scheduleOptions is where and when games may be played.
type scheduleOptions struct {
	Fields      []string
	First, Last time.Time // first and last day
	Open, Close int       // minutes after midnight; games must finish by Close
	Length      time.Duration
	Rest        time.Duration // minimum gap between two games of one team
}

type plannedGame struct {
	gameSpec
	Field string
	Start time.Time
}

// placeGames puts each game on the earliest field and time where the field is free and both teams
// are free and rested, working around busy (games already on the schedule). Teams with the most
// games left go first, then whoever has waited longest. Games that do not fit are returned in left.
//
// One pass can paint itself into a corner, so it retries with shuffled priorities and keeps the
// schedule that leaves out the fewest games, then the one that finishes earliest.
//
// ponytail: random restarts, not a solver; a very tight schedule may still leave out a game that fits.
func placeGames(specs []gameSpec, busy []mydb.Game, opt scheduleOptions) (placed []plannedGame, left []gameSpec) {
	placed, left = placeOnce(specs, busy, opt, 0)
	deadline := time.Now().Add(300 * time.Millisecond)
	for try := 0; try < 200 && time.Now().Before(deadline); try++ {
		p, l := placeOnce(specs, busy, opt, 3)
		if len(l) < len(left) || (len(l) == len(left) && len(p) > 0 && p[len(p)-1].Start.Before(placed[len(placed)-1].Start)) {
			placed, left = p, l
		}
	}
	return placed, left
}

// placeOnce is a single greedy pass; jitter > 0 randomly nudges which game goes next.
func placeOnce(specs []gameSpec, busy []mydb.Game, opt scheduleOptions, jitter int) (placed []plannedGame, left []gameSpec) {
	teamBusy := map[int][]span{}
	fieldBusy := map[string][]span{}
	for _, g := range busy {
		if g.Off() || g.Start.IsZero() {
			continue
		}
		s := gameSpan(g)
		teamBusy[g.HomeTeam.ID] = append(teamBusy[g.HomeTeam.ID], s)
		teamBusy[g.AwayTeam.ID] = append(teamBusy[g.AwayTeam.ID], s)
		if k := fieldKey(g.Location); k != "" {
			fieldBusy[k] = append(fieldBusy[k], s)
		}
	}
	isFree := func(spans []span, start time.Time, rest time.Duration) bool {
		for _, s := range spans {
			if s.overlaps(start.Add(-rest), start.Add(opt.Length+rest)) {
				return false
			}
		}
		return true
	}
	remaining := map[int]int{}
	for _, s := range specs {
		remaining[s.homeTeamID]++
		remaining[s.awayTeamID]++
	}
	lastPlayed := map[int]time.Time{}
	left = append([]gameSpec(nil), specs...)

	y, m, d := opt.First.Date()
	step := int(opt.Length / time.Minute)
	for day := 0; day < maxScheduleDays && len(left) > 0; day++ {
		if time.Date(y, m, d+day, 0, 0, 0, 0, time.Local).After(opt.Last) {
			break
		}
		for min := opt.Open; min+step <= opt.Close && len(left) > 0; min += step {
			start := time.Date(y, m, d+day, 0, min, 0, 0, time.Local)
			for _, field := range opt.Fields {
				if !isFree(fieldBusy[fieldKey(field)], start, 0) {
					continue
				}
				best := -1
				var bestLeft int
				var bestLast time.Time
				for i, s := range left {
					if !isFree(teamBusy[s.homeTeamID], start, opt.Rest) || !isFree(teamBusy[s.awayTeamID], start, opt.Rest) {
						continue
					}
					n := remaining[s.homeTeamID] + remaining[s.awayTeamID]
					if jitter > 0 {
						n += rand.Intn(jitter)
					}
					last := lastPlayed[s.homeTeamID]
					if o := lastPlayed[s.awayTeamID]; o.After(last) {
						last = o
					}
					if best < 0 || n > bestLeft || (n == bestLeft && last.Before(bestLast)) {
						best, bestLeft, bestLast = i, n, last
					}
				}
				if best < 0 {
					continue
				}
				s := left[best]
				left = append(left[:best], left[best+1:]...)
				placed = append(placed, plannedGame{gameSpec: s, Field: field, Start: start})
				taken := span{start, start.Add(opt.Length)}
				if k := fieldKey(field); k != "" {
					fieldBusy[k] = append(fieldBusy[k], taken)
				}
				for _, id := range []int{s.homeTeamID, s.awayTeamID} {
					teamBusy[id] = append(teamBusy[id], taken)
					lastPlayed[id] = start
					remaining[id]--
				}
			}
		}
	}
	return placed, left
}

// gameConflicts describes every scheduled game that clashes with the proposed one: same field, or a
// shared team, at an overlapping time. skipID is the game being edited (0 for a new one).
func gameConflicts(games []mydb.Game, homeID, awayID int, field string, start time.Time, length time.Duration, skipID int) []string {
	if start.IsZero() {
		return nil
	}
	var out []string
	for _, g := range games {
		if g.ID == skipID || g.Off() || g.Start.IsZero() || !gameSpan(g).overlaps(start, start.Add(length)) {
			continue
		}
		when := fmt.Sprintf("%s vs %s at %s", g.HomeTeam.Name, g.AwayTeam.Name, g.Start.Format("Jan 2, 3:04 PM"))
		if k := fieldKey(field); k != "" && k == fieldKey(g.Location) {
			out = append(out, fmt.Sprintf("%s is already in use: %s.", g.Location, when))
		}
		for _, tm := range []mydb.Team{g.HomeTeam, g.AwayTeam} {
			if tm.ID == homeID || tm.ID == awayID {
				out = append(out, fmt.Sprintf("%s is already playing: %s.", tm.Name, when))
			}
		}
	}
	return out
}

type formField struct{ Name, Value string }

type conflictData struct {
	baseData
	Conflicts []string
	Fields    []formField // the submitted form, repeated by "Save anyway"
}

// warnConflicts shows a "save anyway?" page and returns true when the submitted game clashes with
// another one. It stays quiet once confirmed, or when an edit (old) moved nothing.
func (me *Env) warnConflicts(w http.ResponseWriter, r *http.Request, t mydb.Tournament, old mydb.Game, divisionID, homeID, awayID int, field string, start time.Time) bool {
	if r.FormValue("confirm_conflicts") != "" {
		return false
	}
	if old.ID != 0 && old.Start.Equal(start) && fieldKey(old.Location) == fieldKey(field) &&
		old.HomeTeam.ID == homeID && old.AwayTeam.ID == awayID && old.Division.ID == divisionID {
		return false
	}
	length := gameLength(me.DB.ReturnDivisionByID(divisionID))
	conflicts := gameConflicts(me.DB.AllGames(t.ID), homeID, awayID, field, start, length, old.ID)
	if len(conflicts) == 0 {
		return false
	}
	me.showConflicts(w, r, t, conflicts)
	return true
}

// showConflicts renders the "save anyway?" page, which reposts the submitted form with confirm_conflicts.
func (me *Env) showConflicts(w http.ResponseWriter, r *http.Request, t mydb.Tournament, conflicts []string) {
	data := conflictData{baseData: newBaseWithTournament(r, t), Conflicts: conflicts}
	for name, vals := range r.PostForm {
		if name == csrf.TemplateTag || name == "gorilla.csrf.Token" {
			continue
		}
		for _, v := range vals {
			data.Fields = append(data.Fields, formField{name, v})
		}
	}
	sort.SliceStable(data.Fields, func(i, j int) bool { return data.Fields[i].Name < data.Fields[j].Name })
	w.WriteHeader(http.StatusConflict)
	me.render(w, "gameConflict", data)
}

type previewGame struct {
	Home, Away, Field string
	Start             time.Time
	NonCounting       string // team this game does not count for
	Value             string // encoded for the confirmation form
}

type schedulePreviewData struct {
	baseData
	Division    mydb.Division
	GameMinutes int
	Games       []previewGame
	Unplaced    []string
}

// parseClock reads an <input type="time"> value as minutes after midnight.
func parseClock(s string) (int, bool) {
	c, err := time.Parse("15:04", s)
	return c.Hour()*60 + c.Minute(), err == nil
}

// parseScheduleOptions validates the generate form; msg is empty when it is usable.
func parseScheduleOptions(r *http.Request) (opt scheduleOptions, msg string) {
	var err error
	if opt.First, err = time.ParseInLocation("2006-01-02", r.FormValue("first_day"), time.Local); err != nil {
		return opt, "Choose the first day of games."
	}
	opt.Last = opt.First
	if v := r.FormValue("last_day"); v != "" {
		if opt.Last, err = time.ParseInLocation("2006-01-02", v, time.Local); err != nil {
			return opt, "The last day is not a valid date."
		}
	}
	if opt.Last.Before(opt.First) {
		return opt, "The last day must not be before the first day."
	}
	if opt.Last.After(opt.First.AddDate(0, 0, maxScheduleDays-1)) {
		return opt, "Schedule at most one year at a time."
	}
	var ok1, ok2 bool
	opt.Open, ok1 = parseClock(r.FormValue("day_start"))
	opt.Close, ok2 = parseClock(r.FormValue("day_end"))
	if !ok1 || !ok2 || opt.Close <= opt.Open {
		return opt, "Set a daily start time and a later finish time."
	}
	minutes, err := strconv.Atoi(r.FormValue("game_minutes"))
	if err != nil || minutes != mydb.ClampGameMinutes(minutes) {
		return opt, fmt.Sprintf("Game length must be between %d and %d minutes.", mydb.MinGameMinutes, mydb.MaxGameMinutes)
	}
	opt.Length = time.Duration(minutes) * time.Minute
	rest := 0
	if v := r.FormValue("rest_minutes"); v != "" {
		if rest, err = strconv.Atoi(v); err != nil || rest < 0 || rest > 24*60 {
			return opt, "Rest between games must be between 0 and 1440 minutes."
		}
	}
	opt.Rest = time.Duration(rest) * time.Minute

	seen := map[string]bool{}
	for _, v := range append(r.Form["field"], strings.Split(r.FormValue("field_names"), ",")...) {
		if k := fieldKey(v); k != "" && !seen[k] {
			seen[k] = true
			opt.Fields = append(opt.Fields, strings.TrimSpace(v))
		}
	}
	if len(opt.Fields) == 0 {
		opt.Fields = []string{""} // no field chosen: one game at a time, location left blank
	}
	return opt, ""
}

// roundRobinSpecs lists the games to play: capped per team, or every pair once or twice.
func roundRobinSpecs(teams []mydb.Team, maxGames int, double bool) []gameSpec {
	if maxGames > 0 {
		return cappedSchedule(teams, maxGames)
	}
	var specs []gameSpec
	for i := range teams {
		for j := i + 1; j < len(teams); j++ {
			specs = append(specs, gameSpec{homeTeamID: teams[i].ID, awayTeamID: teams[j].ID})
			if double {
				specs = append(specs, gameSpec{homeTeamID: teams[j].ID, awayTeamID: teams[i].ID})
			}
		}
	}
	return specs
}

func encodePlanned(p plannedGame) string {
	return fmt.Sprintf("%d,%d,%d,%d,%s", p.homeTeamID, p.awayTeamID, p.scrimmageFor, p.Start.Unix(), p.Field)
}

func decodePlanned(s string, teams map[int]mydb.Team) (plannedGame, bool) {
	parts := strings.SplitN(s, ",", 5)
	if len(parts) != 5 {
		return plannedGame{}, false
	}
	var n [4]int
	for i := range n {
		v, err := strconv.Atoi(parts[i])
		if err != nil {
			return plannedGame{}, false
		}
		n[i] = v
	}
	p := plannedGame{gameSpec: gameSpec{n[0], n[1], n[2]}, Start: time.Unix(int64(n[3]), 0), Field: strings.TrimSpace(parts[4])}
	ok := teams[p.homeTeamID].ID != 0 && teams[p.awayTeamID].ID != 0 && p.homeTeamID != p.awayTeamID && n[3] > 0 &&
		(p.scrimmageFor == 0 || p.scrimmageFor == p.homeTeamID || p.scrimmageFor == p.awayTeamID)
	return p, ok
}

// ManageGenerateGames serves .../divisions/:did/games/generate for directors and admins. The first
// POST only previews a schedule; the preview posts the exact games back (field "game") to save them.
func (me *Env) ManageGenerateGames(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(ps.ByName("did"))
	if err != nil {
		http.Error(w, "Bad division ID", http.StatusBadRequest)
		return
	}
	div := me.DB.ReturnDivisionByID(did)
	if div.ID == 0 || div.TournamentID != t.ID {
		http.Error(w, "Division does not belong to this tournament", http.StatusBadRequest)
		return
	}
	teams := me.DB.ReturnTeamsByDivisionID(did)
	if len(teams) < 2 {
		me.renderError(w, r, http.StatusBadRequest, "Can't build a schedule", "Need at least 2 teams to generate a schedule.")
		return
	}
	byID := map[int]mydb.Team{}
	for _, tm := range teams {
		byID[tm.ID] = tm
	}
	r.ParseForm()
	if len(r.PostForm["game"]) > 0 {
		me.saveSchedule(w, r, t, div, byID)
		return
	}

	opt, msg := parseScheduleOptions(r)
	if msg != "" {
		me.renderError(w, r, http.StatusBadRequest, "Can't build a schedule", msg)
		return
	}
	maxGames, _ := strconv.Atoi(r.FormValue("max_games_per_team"))
	specs := roundRobinSpecs(teams, maxGames, r.FormValue("round_type") == "double")
	placed, left := placeGames(specs, me.DB.AllGames(t.ID), opt)

	data := schedulePreviewData{baseData: newBaseWithTournament(r, t), Division: div, GameMinutes: int(opt.Length / time.Minute)}
	for _, p := range placed {
		data.Games = append(data.Games, previewGame{
			Home: byID[p.homeTeamID].Name, Away: byID[p.awayTeamID].Name, Field: p.Field, Start: p.Start,
			NonCounting: byID[p.scrimmageFor].Name, Value: encodePlanned(p),
		})
	}
	for _, s := range left {
		data.Unplaced = append(data.Unplaced, byID[s.homeTeamID].Name+" vs "+byID[s.awayTeamID].Name)
	}
	me.render(w, "schedulePreview", data)
}

// saveSchedule stores previewed games. Everything is checked before the first write, so a schedule
// that changed since the preview (or a double click) adds nothing.
func (me *Env) saveSchedule(w http.ResponseWriter, r *http.Request, t mydb.Tournament, div mydb.Division, teams map[int]mydb.Team) {
	minutes, err := strconv.Atoi(r.FormValue("game_minutes"))
	if err != nil || minutes != mydb.ClampGameMinutes(minutes) || len(r.PostForm["game"]) > maxScheduleGame {
		http.Error(w, "Bad schedule", http.StatusBadRequest)
		return
	}
	me.scheduleMu.Lock()
	defer me.scheduleMu.Unlock()
	div.GameMinutes = minutes
	games := me.DB.AllGames(t.ID)
	for i := range games {
		if games[i].Division.ID == div.ID {
			games[i].Division.GameMinutes = minutes
		}
	}
	var plan []plannedGame
	for _, v := range r.PostForm["game"] {
		p, ok := decodePlanned(v, teams)
		if !ok {
			http.Error(w, "Bad schedule", http.StatusBadRequest)
			return
		}
		if c := gameConflicts(games, p.homeTeamID, p.awayTeamID, p.Field, p.Start, gameLength(div), 0); len(c) > 0 {
			me.renderError(w, r, http.StatusConflict, "Schedule not saved",
				"The schedule changed since this preview, so nothing was added. "+c[0]+" Go back and preview again.")
			return
		}
		plan = append(plan, p)
		games = append(games, mydb.Game{ID: -len(plan), Division: div, HomeTeam: teams[p.homeTeamID], AwayTeam: teams[p.awayTeamID], Location: p.Field, Start: p.Start})
	}
	me.DB.SetDivisionGameMinutes(div.ID, minutes)
	for _, p := range plan {
		gid := me.DB.AddGame(t.ID, div.ID, p.homeTeamID, p.awayTeamID, p.Field, p.Start, "")
		if p.scrimmageFor != 0 {
			me.DB.SetGameScrimmage(gid, p.scrimmageFor)
		}
	}
	http.Redirect(w, r, strings.TrimSuffix(r.URL.Path, "generate")+"new", http.StatusSeeOther)
}
