package webhandler

import (
	"sync"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	"github.com/rivo/sessions"
	"github.com/Harnish/tourneyweb/mydb"
)

type contextKey struct{}

// TWUser is the authenticated user injected into every request context.
// ID == 0 means unauthenticated.
type TWUser struct {
	ID      int
	Email   string
	Name    string
	IsAdmin bool
	Roles   []TournamentRole
	Unread  int // unread in-app notifications
}

type TournamentRole struct {
	TournamentID int
	Role         string // "director", "staff", "coach"
	TeamID       int    // non-zero for coach only
}

func (u TWUser) LoggedIn() bool { return u.ID > 0 }

func (u TWUser) IsDirectorFor(tid int) bool {
	for _, r := range u.Roles {
		if r.TournamentID == tid && r.Role == "director" {
			return true
		}
	}
	return false
}

func (u TWUser) IsStaffFor(tid int) bool {
	for _, r := range u.Roles {
		if r.TournamentID == tid && r.Role == "staff" {
			return true
		}
	}
	return false
}

func (u TWUser) IsCoachFor(tid int) bool {
	for _, r := range u.Roles {
		if r.TournamentID == tid && r.Role == "coach" {
			return true
		}
	}
	return false
}

func (u TWUser) IsCoachForTeam(teamID int) bool {
	for _, r := range u.Roles {
		if r.Role == "coach" && r.TeamID == teamID {
			return true
		}
	}
	return false
}

func (u TWUser) CanManage(tid int) bool { return u.IsAdmin || u.IsDirectorFor(tid) }
func (u TWUser) CanScore(tid int) bool {
	return u.IsAdmin || u.IsDirectorFor(tid) || u.IsStaffFor(tid)
}

func userFromContext(ctx context.Context) TWUser {
	user, _ := ctx.Value(contextKey{}).(TWUser)
	return user
}

type Env struct {
	// scoreMu serializes score writes (coach, umpire and staff paths) so status/standings can't interleave.
	// ponytail: global lock; SELECT ... FOR UPDATE in a transaction if we ever run more than one replica
	scoreMu                  sync.Mutex
	regMu                    sync.Mutex // team counts are checked and changed one request at a time
	scheduleMu               sync.Mutex // one generated schedule is checked and saved at a time
	liveMu                   sync.Mutex // guards live
	live                     map[int]liveEntry
	Zone                     *time.Location // where the games are played; nil means the server's own zone
	DB                       mydb.DB
	Email                    *EmailService
	DisableDelete            bool
	DisableEmailVerification bool
	BaseURL                  string
	FollowSecret             []byte // signs emailed unfollow links; empty disables them
}

func New(db mydb.DB, email *EmailService, dd, disableEmailVerification bool, baseURL string) *Env {
	db.PruneLoginAttempts()
	return &Env{
		DB:                       db,
		Email:                    email,
		DisableDelete:            dd,
		DisableEmailVerification: disableEmailVerification,
		BaseURL:                  baseURL,
	}
}

// loginBlocked returns true if ip is currently in a lockout window.
func (me *Env) loginBlocked(ip string) bool {
	a, err := me.DB.GetLoginAttempt(ip)
	if err != nil {
		return false
	}
	return time.Now().Before(a.LockedUntil)
}

func (me *Env) loginFailed(ip string) {
	if err := me.DB.RecordLoginFailure(ip); err != nil {
		slog.Error("login attempt record failed", "err", err)
	}
}

func (me *Env) loginSucceeded(ip string) {
	me.DB.ClearLoginAttempts(ip)
}

// RequestLogger logs every request, loads the authenticated user into context,
// and enforces prefix-level route guards.
func (me *Env) RequestLogger(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwardedip := r.Header.Get("X-Forwarded-For")
		slog.Info("request", "method", r.Method, "path", r.URL.Path, "proto", r.Proto, "ip", forwardedip)

		user := me.loadUser(w, r)
		ctx := context.WithValue(r.Context(), contextKey{}, user)
		r = r.WithContext(ctx)

		// /admin/* requires global admin.
		if strings.HasPrefix(r.URL.Path, "/admin") && !user.IsAdmin {
			slog.Warn("permission denied", "ip", r.RemoteAddr, "method", r.Method, "path", r.URL.Path, "email", user.Email)
			if !user.LoggedIn() {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				me.renderError(w, r, http.StatusForbidden, "Not Authorized", "You don't have permission to access this page.")
			}
			return
		}

		// /tournaments/:tid/manage/* requires CanManage for that tournament.
		// Exception: /roster paths are gated at the handler level (coaches need access).
		if strings.Contains(r.URL.Path, "/manage/") || strings.HasSuffix(r.URL.Path, "/manage") {
			tidStr := extractTID(r.URL.Path)
			if tidStr != "" {
				tid, err := strconv.Atoi(tidStr)
				isRosterPath := strings.Contains(r.URL.Path, "/roster")
				if err != nil || (!user.CanManage(tid) && !isRosterPath) {
					if !user.LoggedIn() {
						http.Redirect(w, r, "/login", http.StatusSeeOther)
					} else {
						me.renderError(w, r, http.StatusForbidden, "Not Authorized", "You must be a tournament director to access this page.")
					}
					return
				}
				if isRosterPath && !user.LoggedIn() {
					http.Redirect(w, r, "/login", http.StatusSeeOther)
					return
				}
			}
		}

		// /tournaments/:tid/score/* requires CanScore for that tournament.
		if strings.Contains(r.URL.Path, "/score/") {
			tidStr := extractTID(r.URL.Path)
			if tidStr != "" {
				tid, err := strconv.Atoi(tidStr)
				if err != nil || !user.CanScore(tid) {
					if !user.LoggedIn() {
						http.Redirect(w, r, "/login", http.StatusSeeOther)
					} else {
						me.renderError(w, r, http.StatusForbidden, "Not Authorized", "You must be a director or staff member to score games for this tournament.")
					}
					return
				}
			}
		}

		h.ServeHTTP(w, r)
	})
}

// locationsFor returns all locations whose AvailableFor is empty or contains sport (case-insensitive).
func (me *Env) locationsFor(sport string) []mydb.Location {
	all := me.DB.GetLocations()
	sport = strings.ToLower(sport)
	var out []mydb.Location
	for _, l := range all {
		if l.AvailableFor == "" || strings.Contains(strings.ToLower(l.AvailableFor), sport) {
			out = append(out, l)
		}
	}
	return out
}

// locationsForTournament returns all locations belonging to the given tournament.
func (me *Env) locationsForTournament(tid int) []mydb.Location {
	return me.DB.GetLocationsByTournamentID(tid)
}

// extractTID pulls the tournament ID string from paths like /tournaments/42/...
func extractTID(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p == "tournaments" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

// loadUser reads the session, fetches user + roles from DB, returns TWUser.
// Returns zero TWUser if not authenticated.
func (me *Env) loadUser(w http.ResponseWriter, r *http.Request) TWUser {
	session, err := sessions.Start(w, r, false)
	if err != nil || session == nil {
		return TWUser{}
	}
	raw := session.Get("user_id", nil)
	userID, ok := raw.(int)
	if !ok || userID == 0 {
		return TWUser{}
	}
	u, err := me.DB.GetUserByID(userID)
	if err != nil || u.ID == 0 {
		return TWUser{}
	}
	dbRoles := me.DB.GetRolesForUser(u.ID)
	roles := make([]TournamentRole, len(dbRoles))
	for i, r := range dbRoles {
		roles[i] = TournamentRole{TournamentID: r.TournamentID, Role: r.Role, TeamID: r.TeamID}
	}
	return TWUser{ID: u.ID, Email: u.Email, Name: u.Name, IsAdmin: u.IsAdmin, Roles: roles, Unread: me.DB.CountUnreadNotifications(u.ID)}
}

func (me *Env) PrintDivision(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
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
		http.Error(w, "Division not found", http.StatusNotFound)
		return
	}
	base := me.followBase(newBaseWithTournament(r, t), r)
	base.LiveVersion = me.liveVersion(t.ID)
	rawTeams := me.DB.ReturnTeamsByDivisionIDWithStats(did)
	rawTeams = me.SortTeams(rawTeams, div.RankingCriteria)
	rows := make([]divisionTeamRow, len(rawTeams))
	for i, team := range rawTeams {
		rows[i] = divisionTeamRow{Team: team, GamesPlayed: me.DB.GamesPlayedByTeam(team.ID)}
	}
	me.render(w, "divisions", divisionData{
		baseData:     base,
		Division:     div,
		Teams:        rows,
		Games:        me.DB.AllGamesByDivision(did),
		RankingLabel: CriteriaRankingLabel(div.RankingCriteria),
	})
}

func (me *Env) DelGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		http.Error(w, "Bad Game ID", http.StatusBadRequest)
		return
	}
	if !me.DisableDelete {
		if game := me.DB.ReturnGameByID(gid); game.ID != 0 && game.TournamentID == t.ID {
			me.notifyGameDeleted(game)
		}
		me.DB.DelGame(gid)
	}
	http.Redirect(w, r, fmt.Sprintf("/admin/tournaments/%d/games", t.ID), http.StatusSeeOther)
}

func (me *Env) ScoreGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		http.Error(w, "Bad Game ID", http.StatusBadRequest)
		return
	}
	game := me.DB.ReturnGameByID(gid)
	if game.ID == 0 || game.TournamentID != t.ID {
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	options := make([]int, 41)
	for i := range options {
		options[i] = i
	}
	me.render(w, "scoreGame", scoreGameData{
		baseData:     newBaseWithTournament(r, t),
		Game:         game,
		ScoreOptions: options,
	})
}

func (me *Env) RecordScore(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		http.Error(w, "Bad game ID", http.StatusBadRequest)
		return
	}
	hscore, err := strconv.Atoi(r.FormValue("homescore"))
	if err != nil {
		http.Error(w, "Bad home score", http.StatusBadRequest)
		return
	}
	ascore, err := strconv.Atoi(r.FormValue("awayscore"))
	if err != nil {
		http.Error(w, "Bad away score", http.StatusBadRequest)
		return
	}
	me.scoreMu.Lock()
	defer me.scoreMu.Unlock()
	before := me.DB.ReturnGameByID(gid)
	if before.ID == 0 || before.TournamentID != t.ID { // the game must belong to the tournament in the URL
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	if !validScore(hscore, ascore) {
		http.Error(w, ErrBadScore.Error(), http.StatusBadRequest)
		return
	}
	if hscore == ascore && me.isBracketGame(gid) {
		http.Error(w, ErrBracketTie.Error(), http.StatusBadRequest)
		return
	}
	me.DB.ScoreGame(gid, hscore, ascore)
	game := me.DB.ReturnGameByID(gid)
	if game.ID == 0 {
		slog.Error("RecordScore: could not re-fetch game after scoring", "gid", gid)
	} else {
		if hscore != ascore {
			winnerID := game.HomeTeam.ID
			if ascore > hscore {
				winnerID = game.AwayTeam.ID
			}
			me.AdvanceBracket(gid, winnerID)
		}
		me.markFinal(game) // a director/staff score is final and clears any dispute
		scorer := userFromContext(r.Context()).ID
		me.notifyGameScored(game, before.Scored, scorer)
		me.notifyFollowers(before, me.DB.ReturnGameByID(gid), scorer)
	}
	dest := fmt.Sprintf("/tournaments/%d/games", t.ID)
	if strings.HasPrefix(r.URL.Path, "/admin/") { // same handler serves both routes; only admins can open /admin
		dest = "/admin" + dest
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (me *Env) Games(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	base := newBaseWithTournament(r, t)
	base.LiveVersion = me.liveVersion(t.ID)
	data := gamesData{
		baseData:    base,
		Games:       me.DB.AllGames(t.ID),
		UmpireGames: map[int]bool{},
	}
	if user := userFromContext(r.Context()); user.LoggedIn() {
		for _, s := range me.DB.UmpireSlotsForUser(user.ID) {
			if s.Status != "declined" {
				data.UmpireGames[s.GameID] = true
			}
		}
	}
	me.render(w, "games", data)
}

func (me *Env) AdminGames(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	me.render(w, "adminGames", adminGamesData{
		baseData:      newBaseWithTournament(r, t),
		Games:         me.DB.AllGames(t.ID),
		DisableDelete: me.DisableDelete,
	})
}

func (me *Env) CreateGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(ps.ByName("did"))
	if err != nil {
		http.Error(w, "Bad division ID", http.StatusBadRequest)
		return
	}
	me.render(w, "createGame", createGameData{
		baseData:      newBaseWithTournament(r, t),
		DivisionID:    did,
		Division:      me.DB.ReturnDivisionByID(did),
		Teams:         me.DB.ReturnTeamsByDivisionID(did),
		Games:         me.DB.AllGamesByDivision(did),
		Locations:     me.locationsFor(t.Sport),
		DisableDelete: me.DisableDelete,
		Ump:           me.slotBlock(t, did, nil),
	})
}

func (me *Env) CreateGameSubmit(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(r.FormValue("divisionid"))
	if err != nil {
		http.Error(w, "Bad DivisionID", http.StatusBadRequest)
		return
	}
	hid, err := strconv.Atoi(r.FormValue("hometeam"))
	if err != nil {
		http.Error(w, "Bad Home team ID", http.StatusBadRequest)
		return
	}
	aid, err := strconv.Atoi(r.FormValue("awayteam"))
	if err != nil {
		http.Error(w, "Bad Away team ID", http.StatusBadRequest)
		return
	}
	if aid == hid {
		http.Error(w, "Must select a different team as an opponent.", http.StatusBadRequest)
		return
	}
	startTime, _ := time.ParseInLocation("2006-01-02T15:04", r.FormValue("datetime"), time.Local)
	choices := parseSlotChoices(r, me.slotCount(did, 0))
	if msg := me.validateSlotsFor(t, choices, startTime, 0); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if me.warnConflicts(w, r, t, mydb.Game{}, did, hid, aid, r.FormValue("location"), startTime) {
		return
	}
	newID := me.DB.AddGame(t.ID, did, hid, aid, r.FormValue("location"), startTime, "")
	if msg := me.applySlots(me.DB.ReturnGameByID(newID), choices); msg != "" {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/admin/tournaments/%d/divisions/%d/games/new", t.ID, did), http.StatusSeeOther)
}

func (me *Env) EditGame(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	gid, err := strconv.Atoi(ps.ByName("gid"))
	if err != nil {
		slog.Error("EditGame bad ID", "err", err)
		http.Error(w, "Bad Game ID", http.StatusBadRequest)
		return
	}
	game := me.DB.ReturnGameByID(gid)
	if game.ID == 0 {
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost {
		did, err := strconv.Atoi(r.FormValue("divisionid"))
		if err != nil {
			http.Error(w, "Bad Division ID", http.StatusBadRequest)
			return
		}
		hid, err := strconv.Atoi(r.FormValue("hometeam"))
		if err != nil {
			http.Error(w, "Bad Home Team ID", http.StatusBadRequest)
			return
		}
		aid, err := strconv.Atoi(r.FormValue("awayteam"))
		if err != nil {
			http.Error(w, "Bad Away Team ID", http.StatusBadRequest)
			return
		}
		if hid == aid {
			http.Error(w, "Home and away team must be different", http.StatusBadRequest)
			return
		}
		div := me.DB.ReturnDivisionByID(did)
		if div.ID == 0 || div.TournamentID != t.ID {
			http.Error(w, "Division does not belong to this tournament", http.StatusBadRequest)
			return
		}
		homeTeam := me.DB.ReturnTeamByID(hid)
		if homeTeam.ID == 0 || homeTeam.TournamentID != t.ID {
			http.Error(w, "Home team does not belong to this tournament", http.StatusBadRequest)
			return
		}
		awayTeam := me.DB.ReturnTeamByID(aid)
		if awayTeam.ID == 0 || awayTeam.TournamentID != t.ID {
			http.Error(w, "Away team does not belong to this tournament", http.StatusBadRequest)
			return
		}
		startTime, _ := time.ParseInLocation("2006-01-02T15:04", r.FormValue("datetime"), time.Local)
		choices := parseSlotChoices(r, me.slotCount(did, gid))
		if msg := me.validateSlotsFor(t, choices, startTime, gid); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		if me.warnConflicts(w, r, t, game, did, hid, aid, r.FormValue("location"), startTime) {
			return
		}
		me.DB.UpdateGame(gid, did, hid, aid, r.FormValue("location"), startTime, game.Umpire)
		updated := me.DB.ReturnGameByID(gid)
		me.notifyGameChanged(game, updated)
		me.notifyReschedule(game, updated, userFromContext(r.Context()).ID)
		if msg := me.applySlots(updated, choices); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/admin/tournaments/%d/games", t.ID), http.StatusSeeOther)
		return
	}
	me.render(w, "editGame", editGameData{
		baseData:  newBaseWithTournament(r, t),
		Game:      game,
		Teams:     me.DB.ReturnTeamsByTournamentID(t.ID),
		Divisions: me.DB.ReturnDivisions(t.ID),
		Locations: me.locationsFor(t.Sport),
		Ump:       me.slotBlock(t, game.Division.ID, &game),
	})
}

