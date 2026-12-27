package mydb

import (
	"slices"
	"database/sql"
	"errors"
	"sort"
	"sync"
	"time"
)

// FakeDB is an in-memory implementation of DB for use in tests.
type FakeDB struct {
	mu            sync.Mutex
	nextID        int
	tournaments   map[int]Tournament
	divisions     map[int]Division
	teams         map[int]Team
	games         map[int]Game
	gamesByTeam   []gameByTeamRow
	users         map[int]User
	roles         []TournamentRole
	invitations   map[int]Invitation
	locations     map[int]Location
	loginAttempts map[string]LoginAttempt
	verifCodes    []fakeVerifCode
	news          []NewsItem
	brackets      map[int]Bracket
	bracketSeeds  []BracketSeed
	bracketGames  map[int]BracketGame
	players       map[int]Player
	umpires       map[int]fakeUmpireProfile
	umpVerified   map[[2]int]bool      // {tournamentID, userID}
	umpExpired    map[[2]int]time.Time // {tournamentID, userID} -> flagged at
	umpNeeded     map[int]int
	umpSlots      []UmpireSlot
	extraRoles    []ExtraRole
	roleNeeds     map[[2]int]int // {divisionID, roleID} → needed
	roleSlots     []RoleSlot
	notifications []Notification
	muteScore     map[int]bool
	muteFollow    map[int]bool
	follows       []Follow
	payRate       map[int]int
	scoreReports  []ScoreReport
	availability  map[[2]int]Availability // {userID, tournamentID}
	regSettings   map[int]RegSettings
	regText       map[int][2]string // tournamentID -> instructions, waiver
	registrations []Registration
}

type gameByTeamRow struct {
	id            int
	tournamentID  int
	divisionID    int
	teamID        int
	opponentID    int
	gameID        int
	teamScore     int
	opponentScore int
}

type fakeVerifCode struct {
	id           int
	tournamentID int
	code         string
	redeemed     bool
}

func NewFakeDB() *FakeDB {
	return &FakeDB{
		nextID:        1,
		tournaments:   make(map[int]Tournament),
		divisions:     make(map[int]Division),
		teams:         make(map[int]Team),
		games:         make(map[int]Game),
		users:         make(map[int]User),
		invitations:   make(map[int]Invitation),
		locations:     make(map[int]Location),
		loginAttempts: make(map[string]LoginAttempt),
		brackets:      make(map[int]Bracket),
		bracketGames:  make(map[int]BracketGame),
		players:       make(map[int]Player),
		umpires:       make(map[int]fakeUmpireProfile),
		umpVerified:   make(map[[2]int]bool),
		umpExpired:    make(map[[2]int]time.Time),
		availability:  make(map[[2]int]Availability),
		muteScore:     make(map[int]bool),
		muteFollow:    make(map[int]bool),
		payRate:       make(map[int]int),
		umpNeeded:     make(map[int]int),
		roleNeeds:     make(map[[2]int]int),
	}
}

func (f *FakeDB) newID() int {
	id := f.nextID
	f.nextID++
	return id
}

// --- Tournaments ---

func (f *FakeDB) AddTournament(name, sport, location, notes string, date time.Time, status string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.tournaments[id] = Tournament{ID: id, Name: name, Sport: sport, Location: location, Notes: notes, StartDate: date, Status: status, Kind: "tournament"}
	return id
}

func (f *FakeDB) ReturnTournaments() []Tournament {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Tournament, 0, len(f.tournaments))
	for _, t := range f.tournaments {
		out = append(out, t)
	}
	return out
}

func (f *FakeDB) ReturnTournamentByID(id int) Tournament {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tournaments[id]
}

func (f *FakeDB) ReturnTournamentsComingUp() []Tournament {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	cutoff := now.AddDate(0, 0, 7)
	var out []Tournament
	for _, t := range f.tournaments {
		if !t.IsLeague() && t.Status == "published" && !t.StartDate.Before(now) && !t.StartDate.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

func (f *FakeDB) ReturnTournamentsRecent() []Tournament {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	cutoff := now.AddDate(0, 0, -7)
	var out []Tournament
	for _, t := range f.tournaments {
		if !t.IsLeague() && t.Status == "published" && !t.StartDate.Before(cutoff) && t.StartDate.Before(now) {
			out = append(out, t)
		}
	}
	return out
}

func (f *FakeDB) ReturnTournamentsFuture(page int) ([]Tournament, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, 7)
	var all []Tournament
	for _, t := range f.tournaments {
		if !t.IsLeague() && t.Status == "published" && t.StartDate.After(cutoff) {
			all = append(all, t)
		}
	}
	if page < 1 {
		page = 1
	}
	return paginate(all, page)
}

func (f *FakeDB) ReturnTournamentsPast(page int) ([]Tournament, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -7)
	var all []Tournament
	for _, t := range f.tournaments {
		if !t.IsLeague() && t.Status == "published" && t.StartDate.Before(cutoff) {
			all = append(all, t)
		}
	}
	if page < 1 {
		page = 1
	}
	return paginate(all, page)
}

func (f *FakeDB) ReturnDraftTournaments() []Tournament {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Tournament
	for _, t := range f.tournaments {
		if t.Status == "draft" {
			out = append(out, t)
		}
	}
	return out
}

func paginate(items []Tournament, page int) ([]Tournament, int) {
	total := len(items)
	start := (page - 1) * 20
	if start >= total {
		return nil, total
	}
	end := start + 20
	if end > total {
		end = total
	}
	return items[start:end], total
}

func (f *FakeDB) DelTournament(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tournaments, id)
	f.delFollowsLocked(func(x Follow) bool {
		switch x.Kind {
		case "tournament":
			return x.TargetID == id
		case "division":
			return f.divisions[x.TargetID].TournamentID == id
		case "team":
			return f.teams[x.TargetID].TournamentID == id
		}
		return false
	})
	for _, r := range append([]ExtraRole(nil), f.extraRoles...) {
		if r.TournamentID == id {
			f.delRoleLocked(r.ID)
		}
	}
}

func (f *FakeDB) UpdateTournament(id int, name, sport, location, notes string, date time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tournaments[id]; ok {
		t.Name = name
		t.Sport = sport
		t.Location = location
		t.Notes = notes
		t.StartDate = date
		f.tournaments[id] = t
	}
}

func (f *FakeDB) SetTournamentExtras(id int, html string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tournaments[id]; ok {
		t.ExtrasHTML = html
		f.tournaments[id] = t
	}
}

func (f *FakeDB) SetTournamentRules(id int, html string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.tournaments[id]; ok {
		t.RulesHTML = html
		f.tournaments[id] = t
	}
}

func (f *FakeDB) SetTournamentDefaultRanking(id int, criteria []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tournaments[id]
	t.DefaultRankingCriteria = criteria
	f.tournaments[id] = t
}

// --- Divisions ---

func (f *FakeDB) AddDivision(tournamentID int, name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.divisions[id] = Division{
		GameMinutes:     120,
		ID:              id,
		TournamentID:    tournamentID,
		Name:            name,
		RankingCriteria: DefaultRankingCriteria,
		Phase:           "pool",
	}
	return id
}

func (f *FakeDB) DelDivision(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.divisions, id)
	f.delFollowsLocked(func(x Follow) bool { return x.Kind == "division" && x.TargetID == id })
	for k := range f.roleNeeds {
		if k[0] == id {
			delete(f.roleNeeds, k)
		}
	}
}

func (f *FakeDB) UpdateDivision(id int, name string, criteria []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.divisions[id]; ok {
		d.Name = name
		if len(criteria) == 0 {
			d.RankingCriteria = DefaultRankingCriteria
		} else {
			d.RankingCriteria = make([]string, len(criteria))
			copy(d.RankingCriteria, criteria)
		}
		f.divisions[id] = d
	}
}

func (f *FakeDB) SetDivisionRules(id int, html string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.divisions[id]; ok {
		d.RulesHTML = html
		f.divisions[id] = d
	}
}

func (f *FakeDB) ReturnDivisions(tournamentID int) []Division {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Division
	for _, d := range f.divisions {
		if d.TournamentID == tournamentID {
			out = append(out, d)
		}
	}
	return out
}

func (f *FakeDB) ReturnDivisionByID(id int) Division {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.divisions[id]
}

// --- Teams ---

func (f *FakeDB) AddTeam(tournamentID, divisionID int, name, coach string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.teams[id] = Team{
		ID:           id,
		TournamentID: tournamentID,
		Division:     f.divisions[divisionID],
		Name:         name,
		Coach:        coach,
	}
}

func (f *FakeDB) DelTeam(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.teams, id)
	f.roles = slices.DeleteFunc(f.roles, func(r TournamentRole) bool { return r.TeamID == id })
	for k, inv := range f.invitations {
		if inv.TeamID == id {
			delete(f.invitations, k)
		}
	}
	for i := range f.registrations {
		if f.registrations[i].TeamID == id {
			f.registrations[i].TeamID = 0
		}
	}
	f.delFollowsLocked(func(x Follow) bool { return x.Kind == "team" && x.TargetID == id })
}

func (f *FakeDB) ReturnTeamsByTournamentID(tournamentID int) []Team {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Team
	for _, t := range f.teams {
		if t.TournamentID == tournamentID {
			out = append(out, t)
		}
	}
	return out
}

func (f *FakeDB) UpdateTeam(id, divisionID int, name, coach string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.teams[id]; ok {
		t.Division = f.divisions[divisionID]
		t.Name = name
		t.Coach = coach
		f.teams[id] = t
	}
}

func (f *FakeDB) SetTeamGameChanger(id int, gcURL string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t, ok := f.teams[id]; ok {
		t.GameChangerURL = gcURL
		f.teams[id] = t
	}
}

func (f *FakeDB) ReturnTeamsByDivisionID(divisionID int) []Team {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Team
	for _, t := range f.teams {
		if t.Division.ID == divisionID {
			out = append(out, t)
		}
	}
	return out
}

// ReturnTeamsByDivisionIDWithStats inlines stat computation to avoid re-acquiring the mutex.
func (f *FakeDB) ReturnTeamsByDivisionIDWithStats(divisionID int) []Team {
	f.mu.Lock()
	defer f.mu.Unlock()
	var teams []Team
	for _, t := range f.teams {
		if t.Division.ID == divisionID {
			teams = append(teams, t)
		}
	}
	for i := range teams {
		id := teams[i].ID
		for _, r := range f.gamesByTeam {
			if r.teamID == id {
				if r.teamScore > r.opponentScore {
					teams[i].Wins++
				} else if r.teamScore < r.opponentScore {
					teams[i].Losses++
				}
				teams[i].RunsFor += r.teamScore
				teams[i].RunsAgainst += r.opponentScore
			}
		}
	}
	return teams
}

func (f *FakeDB) ReturnTeamByID(id int) Team {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.teams[id]
}

func (f *FakeDB) TeamWins(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.teamID == id && r.teamScore > r.opponentScore {
			n++
		}
	}
	return n
}

func (f *FakeDB) TeamLosses(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.teamID == id && r.teamScore < r.opponentScore {
			n++
		}
	}
	return n
}

func (f *FakeDB) TeamScoredFor(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.teamID == id {
			n += r.teamScore
		}
	}
	return n
}

func (f *FakeDB) TeamScoredAgainst(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.teamID == id {
			n += r.opponentScore
		}
	}
	return n
}

func (f *FakeDB) GamesPlayedByTeam(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.teamID == id {
			n++
		}
	}
	return n
}

// --- Games ---

func (f *FakeDB) AddGame(tournamentID, divisionID, homeTeamID, awayTeamID int, location string, startTime time.Time, umpire string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.games[id] = Game{
		ID:           id,
		TournamentID: tournamentID,
		Division:     f.divisions[divisionID],
		HomeTeam:     f.teams[homeTeamID],
		AwayTeam:     f.teams[awayTeamID],
		Location:     location,
		Start:        startTime,
		Umpire:       umpire,
	}
	return id
}

func (f *FakeDB) AllGamesByDivision(divisionID int) []Game {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Game
	for _, g := range f.games {
		if g.Division.ID == divisionID {
			out = append(out, g)
		}
	}
	return out
}

func (f *FakeDB) AllGamesByTeam(teamID int) []Game {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Game
	for _, g := range f.games {
		if g.HomeTeam.ID == teamID || g.AwayTeam.ID == teamID {
			out = append(out, g)
		}
	}
	return out
}

func (f *FakeDB) ReturnGameByID(gameID int) Game {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.games[gameID]
}

func (f *FakeDB) DelGame(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.games, id)
	kept := f.umpSlots[:0]
	for _, s := range f.umpSlots {
		if s.GameID != id {
			kept = append(kept, s)
		}
	}
	f.umpSlots = kept
	roleSlots := f.roleSlots[:0]
	for _, s := range f.roleSlots {
		if s.GameID != id {
			roleSlots = append(roleSlots, s)
		}
	}
	f.roleSlots = roleSlots
	reports := f.scoreReports[:0]
	for _, r := range f.scoreReports {
		if r.GameID != id {
			reports = append(reports, r)
		}
	}
	f.scoreReports = reports
}

func (f *FakeDB) UpdateGame(id, divisionID, homeTeamID, awayTeamID int, location string, startTime time.Time, umpire string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.games[id]
	if !ok {
		return
	}
	teamsChanged := g.HomeTeam.ID != homeTeamID || g.AwayTeam.ID != awayTeamID
	g.Division = f.divisions[divisionID]
	g.HomeTeam = f.teams[homeTeamID]
	g.AwayTeam = f.teams[awayTeamID]
	g.Location = location
	if g.PlayStatus == Postponed && !g.Start.Equal(startTime) {
		g.PlayStatus = ""
	}
	g.Start = startTime
	g.Umpire = umpire
	f.games[id] = g
	if teamsChanged {
		f.clearScoreReportsLocked(id)
	}
	if g.Scored {
		f.removeGamesByTeamLocked(id)
		if g.ScrimmageTeamID != g.HomeTeam.ID {
			f.gamesByTeam = append(f.gamesByTeam,
				gameByTeamRow{id: f.newID(), tournamentID: g.TournamentID, divisionID: g.Division.ID, teamID: g.HomeTeam.ID, opponentID: g.AwayTeam.ID, gameID: id, teamScore: g.HomeScore, opponentScore: g.AwayScore},
			)
		}
		if g.ScrimmageTeamID != g.AwayTeam.ID {
			f.gamesByTeam = append(f.gamesByTeam,
				gameByTeamRow{id: f.newID(), tournamentID: g.TournamentID, divisionID: g.Division.ID, teamID: g.AwayTeam.ID, opponentID: g.HomeTeam.ID, gameID: id, teamScore: g.AwayScore, opponentScore: g.HomeScore},
			)
		}
	}
}

func (f *FakeDB) AllGames(tournamentID int) []Game {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Game
	for _, g := range f.games {
		if g.TournamentID == tournamentID {
			out = append(out, g)
		}
	}
	return out
}

func (f *FakeDB) SetGamePlayStatus(id int, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if g, ok := f.games[id]; ok {
		g.PlayStatus = status
		f.games[id] = g
	}
}

func (f *FakeDB) SetGameScrimmage(gameID, teamID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if g, ok := f.games[gameID]; ok {
		g.ScrimmageTeamID = teamID
		f.games[gameID] = g
	}
}

func (f *FakeDB) ScoreGame(gid, hscore, ascore int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.games[gid]
	if !ok {
		return
	}
	g.HomeScore = hscore
	g.AwayScore = ascore
	g.Scored = true
	g.PlayStatus = ""
	f.games[gid] = g
	f.removeGamesByTeamLocked(gid)
	if g.ScrimmageTeamID != g.HomeTeam.ID {
		f.gamesByTeam = append(f.gamesByTeam,
			gameByTeamRow{id: f.newID(), tournamentID: g.TournamentID, divisionID: g.Division.ID, teamID: g.HomeTeam.ID, opponentID: g.AwayTeam.ID, gameID: gid, teamScore: hscore, opponentScore: ascore},
		)
	}
	if g.ScrimmageTeamID != g.AwayTeam.ID {
		f.gamesByTeam = append(f.gamesByTeam,
			gameByTeamRow{id: f.newID(), tournamentID: g.TournamentID, divisionID: g.Division.ID, teamID: g.AwayTeam.ID, opponentID: g.HomeTeam.ID, gameID: gid, teamScore: ascore, opponentScore: hscore},
		)
	}
}

func (f *FakeDB) DeleteTeamScore(gameID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeGamesByTeamLocked(gameID)
	if g, ok := f.games[gameID]; ok {
		g.Scored = false
		g.HomeScore = 0
		g.AwayScore = 0
		f.games[gameID] = g
	}
}

func (f *FakeDB) AddTeamScore(tournamentID, divisionID, teamID, opponentID, gameID, teamScore, opponentScore int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gamesByTeam = append(f.gamesByTeam, gameByTeamRow{
		id: f.newID(), tournamentID: tournamentID, divisionID: divisionID,
		teamID: teamID, opponentID: opponentID, gameID: gameID,
		teamScore: teamScore, opponentScore: opponentScore,
	})
}

func (f *FakeDB) DidTeamABeatTeamB(teamAID, teamBID int) (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.gamesByTeam {
		if r.teamID == teamAID && r.opponentID == teamBID {
			return true, r.teamScore > r.opponentScore
		}
	}
	return false, false
}

func (f *FakeDB) RunsAllowedInHeadToHead(teamAID, teamBID int) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	found := false
	for _, r := range f.gamesByTeam {
		if r.teamID == teamAID && r.opponentID == teamBID {
			total += r.opponentScore
			found = true
		}
	}
	return total, found
}

func (f *FakeDB) IsGameScored(id int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.gamesByTeam {
		if r.gameID == id {
			n++
		}
	}
	return n == 2
}

func (f *FakeDB) removeGamesByTeamLocked(gameID int) {
	kept := f.gamesByTeam[:0]
	for _, r := range f.gamesByTeam {
		if r.gameID != gameID {
			kept = append(kept, r)
		}
	}
	f.gamesByTeam = kept
}

// --- Users ---

func (f *FakeDB) CountUsers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.users)
}

func (f *FakeDB) CreateUser(email, name, passwordHash, verificationToken string, emailVerified, isAdmin bool) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == email {
			return User{}, errors.New("duplicate email")
		}
	}
	id := f.newID()
	u := User{
		ID:                id,
		Email:             email,
		Name:              name,
		PasswordHash:      passwordHash,
		VerificationToken: verificationToken,
		EmailVerified:     emailVerified,
		IsAdmin:           isAdmin,
		CreatedAt:         time.Now(),
	}
	f.users[id] = u
	return u, nil
}

func (f *FakeDB) GetUserByEmail(email string) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == email {
			return u, nil
		}
	}
	return User{}, sql.ErrNoRows
}

func (f *FakeDB) GetUserByID(id int) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	if !ok {
		return User{}, sql.ErrNoRows
	}
	return u, nil
}

func (f *FakeDB) GetUserByVerificationToken(token string) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token == "" {
		return User{}, sql.ErrNoRows
	}
	for _, u := range f.users {
		if u.VerificationToken == token {
			return u, nil
		}
	}
	return User{}, sql.ErrNoRows
}

func (f *FakeDB) GetUserByResetToken(token string) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token == "" {
		return User{}, sql.ErrNoRows
	}
	for _, u := range f.users {
		if u.ResetToken == token {
			return u, nil
		}
	}
	return User{}, sql.ErrNoRows
}

func (f *FakeDB) MarkEmailVerified(userID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[userID]; ok {
		u.EmailVerified = true
		u.VerificationToken = ""
		f.users[userID] = u
	}
}

func (f *FakeDB) SetVerificationToken(userID int, token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[userID]; ok {
		u.VerificationToken = token
		f.users[userID] = u
	}
}

func (f *FakeDB) SetResetToken(userID int, token string, expires time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[userID]; ok {
		u.ResetToken = token
		u.ResetExpires = expires
		f.users[userID] = u
	}
}

func (f *FakeDB) UpdatePassword(userID int, passwordHash string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[userID]; ok {
		u.PasswordHash = passwordHash
		u.ResetToken = ""
		u.ResetExpires = time.Time{}
		f.users[userID] = u
	}
}

// --- Roles ---

func (f *FakeDB) GetRolesForUser(userID int) []TournamentRole {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []TournamentRole
	for _, r := range f.roles {
		if r.UserID == userID {
			out = append(out, r)
		}
	}
	return out
}

func (f *FakeDB) GetRolesForTournament(tournamentID int) []TournamentRole {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []TournamentRole
	for _, r := range f.roles {
		if r.TournamentID == tournamentID {
			out = append(out, r)
		}
	}
	return out
}

func (f *FakeDB) AssignRole(userID, tournamentID int, role string, teamID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.roles {
		if r.UserID == userID && r.TournamentID == tournamentID {
			f.roles[i].Role = role
			f.roles[i].TeamID = teamID
			return nil
		}
	}
	f.roles = append(f.roles, TournamentRole{
		ID: f.newID(), UserID: userID, TournamentID: tournamentID, Role: role, TeamID: teamID,
	})
	return nil
}

func (f *FakeDB) RemoveRole(userID, tournamentID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.roles[:0]
	for _, r := range f.roles {
		if !(r.UserID == userID && r.TournamentID == tournamentID) {
			kept = append(kept, r)
		}
	}
	f.roles = kept
}

func (f *FakeDB) CreateInvitation(email string, tournamentID int, role string, teamID int, token string, expires time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.invitations[id] = Invitation{
		ID: id, Email: email, TournamentID: tournamentID,
		Role: role, TeamID: teamID, Token: token, ExpiresAt: expires,
	}
	return nil
}

func (f *FakeDB) GetInvitationByEmail(email string) (Invitation, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var latest Invitation
	found := false
	for _, inv := range f.invitations {
		if inv.Email == email && (!found || inv.ID > latest.ID) {
			latest = inv
			found = true
		}
	}
	return latest, found
}

func (f *FakeDB) GetInvitationByToken(token string) (Invitation, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invitations {
		if inv.Token == token {
			return inv, true
		}
	}
	return Invitation{}, false
}

func (f *FakeDB) DeleteInvitation(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.invitations, id)
}

// --- Locations ---

func (f *FakeDB) AddLocation(name, address, availableFor string, lat, lng float64, tournamentID int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.locations[id] = Location{ID: id, Name: name, Address: address, AvailableFor: availableFor, Latitude: lat, Longitude: lng, TournamentID: tournamentID}
	return id
}

func (f *FakeDB) GetLocations() []Location {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Location, 0, len(f.locations))
	for _, l := range f.locations {
		out = append(out, l)
	}
	return out
}

func (f *FakeDB) GetLocationByID(id int) Location {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locations[id]
}

func (f *FakeDB) GetLocationsByTournamentID(tournamentID int) []Location {
	if tournamentID == 0 {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Location
	for _, l := range f.locations {
		if l.TournamentID == tournamentID {
			out = append(out, l)
		}
	}
	return out
}

func (f *FakeDB) UpdateLocation(id int, name, address, availableFor string, lat, lng float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.locations[id]; ok {
		l.Name = name
		l.Address = address
		l.AvailableFor = availableFor
		l.Latitude = lat
		l.Longitude = lng
		f.locations[id] = l
	}
}

func (f *FakeDB) DelLocation(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.locations, id)
}

// --- Login rate limiting ---

func (f *FakeDB) GetLoginAttempt(ip string) (LoginAttempt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loginAttempts[ip], nil
}

func (f *FakeDB) RecordLoginFailure(ip string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.loginAttempts[ip]
	a.IP = ip
	a.Count++
	delay := time.Duration(1<<min(a.Count, 8)) * time.Second
	a.LockedUntil = time.Now().Add(delay)
	f.loginAttempts[ip] = a
	return nil
}

func (f *FakeDB) ClearLoginAttempts(ip string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.loginAttempts, ip)
	return nil
}

func (f *FakeDB) PruneLoginAttempts() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cutoff := time.Now().Add(-24 * time.Hour)
	for ip, a := range f.loginAttempts {
		if a.LockedUntil.Before(cutoff) {
			delete(f.loginAttempts, ip)
		}
	}
	return nil
}

// --- Verification codes ---

func (f *FakeDB) IssueVerificationCode(tournamentID int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, err := generateVerificationCode()
	if err != nil {
		return "", err
	}
	f.verifCodes = append(f.verifCodes, fakeVerifCode{id: f.newID(), tournamentID: tournamentID, code: code})
	return code, nil
}

func (f *FakeDB) RedeemVerificationCode(code string, tournamentID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, vc := range f.verifCodes {
		if vc.code == code {
			if vc.tournamentID != tournamentID {
				return errors.New("invalid code")
			}
			if vc.redeemed {
				return errors.New("code already used")
			}
			f.verifCodes[i].redeemed = true
			if t, ok := f.tournaments[tournamentID]; ok {
				t.Status = "published"
				f.tournaments[tournamentID] = t
			}
			return nil
		}
	}
	return errors.New("invalid code")
}

// --- News ---

func (f *FakeDB) AddNews(tournamentID int, title, body string, authorID int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.news = append(f.news, NewsItem{
		ID:           id,
		TournamentID: tournamentID,
		Title:        title,
		Body:         body,
		CreatedAt:    time.Now(),
		AuthorID:     authorID,
	})
	return id
}

func (f *FakeDB) GetSiteNews() []NewsItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []NewsItem
	for i := len(f.news) - 1; i >= 0; i-- {
		if f.news[i].TournamentID == 0 {
			out = append(out, f.news[i])
			if len(out) >= 10 {
				break
			}
		}
	}
	return out
}

func (f *FakeDB) GetTournamentNews(tournamentID int) []NewsItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []NewsItem
	for i := len(f.news) - 1; i >= 0; i-- {
		if f.news[i].TournamentID == tournamentID {
			out = append(out, f.news[i])
		}
	}
	return out
}

func (f *FakeDB) GetNewsByID(id int) (NewsItem, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.news {
		if n.ID == id {
			return n, true
		}
	}
	return NewsItem{}, false
}

func (f *FakeDB) UpdateNews(id int, title, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, n := range f.news {
		if n.ID == id {
			f.news[i].Title = title
			f.news[i].Body = body
			return
		}
	}
}

func (f *FakeDB) DeleteNews(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, n := range f.news {
		if n.ID == id {
			f.news = append(f.news[:i], f.news[i+1:]...)
			return
		}
	}
}

// --- Brackets ---

func (f *FakeDB) CreateBracket(divisionID int, format string, size int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.brackets[id] = Bracket{ID: id, DivisionID: divisionID, Format: format, Status: "seeding", Size: size}
	return id
}

func (f *FakeDB) GetBracketByID(id int) Bracket {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.brackets[id]
}

func (f *FakeDB) GetBracketByDivisionID(divisionID int) Bracket {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.brackets {
		if b.DivisionID == divisionID {
			return b
		}
	}
	return Bracket{}
}

func (f *FakeDB) SetBracketStatus(bracketID int, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.brackets[bracketID]; ok {
		b.Status = status
		f.brackets[bracketID] = b
	}
}

func (f *FakeDB) AddBracketSeed(bracketID, seed, teamID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	name := ""
	if t, ok := f.teams[teamID]; ok {
		name = t.Name
	}
	f.bracketSeeds = append(f.bracketSeeds, BracketSeed{ID: id, BracketID: bracketID, Seed: seed, TeamID: teamID, TeamName: name})
}

func (f *FakeDB) GetBracketSeeds(bracketID int) []BracketSeed {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []BracketSeed
	for _, s := range f.bracketSeeds {
		if s.BracketID == bracketID {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seed < out[j].Seed })
	return out
}

func (f *FakeDB) UpdateBracketSeeds(bracketID int, teamIDs []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var remaining []BracketSeed
	for _, s := range f.bracketSeeds {
		if s.BracketID != bracketID {
			remaining = append(remaining, s)
		}
	}
	f.bracketSeeds = remaining
	for i, tid := range teamIDs {
		id := f.newID()
		name := ""
		if t, ok := f.teams[tid]; ok {
			name = t.Name
		}
		f.bracketSeeds = append(f.bracketSeeds, BracketSeed{ID: id, BracketID: bracketID, Seed: i + 1, TeamID: tid, TeamName: name})
	}
}

func (f *FakeDB) AddBracketGame(bracketID, round, position int, side string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.bracketGames[id] = BracketGame{ID: id, BracketID: bracketID, Side: side, Round: round, Position: position}
	return id
}

func (f *FakeDB) SetBracketGameTeams(id, topTeamID, bottomTeamID int, topIsBye, bottomIsBye bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if bg, ok := f.bracketGames[id]; ok {
		bg.TopTeamID = topTeamID
		bg.BottomTeamID = bottomTeamID
		bg.TopIsBye = topIsBye
		bg.BottomIsBye = bottomIsBye
		if t, ok2 := f.teams[topTeamID]; ok2 {
			bg.TopTeamName = t.Name
		}
		if t, ok2 := f.teams[bottomTeamID]; ok2 {
			bg.BottomTeamName = t.Name
		}
		f.bracketGames[id] = bg
	}
}

func (f *FakeDB) SetBracketGameTopTeam(id, teamID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if bg, ok := f.bracketGames[id]; ok {
		bg.TopTeamID = teamID
		if t, ok2 := f.teams[teamID]; ok2 {
			bg.TopTeamName = t.Name
		}
		f.bracketGames[id] = bg
	}
}

func (f *FakeDB) SetBracketGameBottomTeam(id, teamID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if bg, ok := f.bracketGames[id]; ok {
		bg.BottomTeamID = teamID
		if t, ok2 := f.teams[teamID]; ok2 {
			bg.BottomTeamName = t.Name
		}
		f.bracketGames[id] = bg
	}
}

func (f *FakeDB) SetBracketGameWinner(id, winnerTeamID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if bg, ok := f.bracketGames[id]; ok {
		bg.WinnerTeamID = winnerTeamID
		if t, ok2 := f.teams[winnerTeamID]; ok2 {
			bg.WinnerTeamName = t.Name
		}
		f.bracketGames[id] = bg
	}
}

func (f *FakeDB) SetBracketGameGameID(id, gameID int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if bg, ok := f.bracketGames[id]; ok {
		bg.GameID = gameID
		f.bracketGames[id] = bg
	}
}

func (f *FakeDB) GetBracketGameByID(id int) BracketGame {
	f.mu.Lock()
	defer f.mu.Unlock()
	bg := f.bracketGames[id]
	if bg.GameID != 0 {
		if g, ok := f.games[bg.GameID]; ok {
			bg.Game = g
		}
	}
	return bg
}

func (f *FakeDB) GetBracketGameByGameID(gameID int) BracketGame {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, bg := range f.bracketGames {
		if bg.GameID == gameID {
			if g, ok := f.games[bg.GameID]; ok {
				bg.Game = g
			}
			return bg
		}
	}
	return BracketGame{}
}

func (f *FakeDB) GetBracketGameByRoundPosition(bracketID int, side string, round, position int) BracketGame {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, bg := range f.bracketGames {
		if bg.BracketID == bracketID && bg.Side == side && bg.Round == round && bg.Position == position {
			if bg.GameID != 0 {
				if g, ok := f.games[bg.GameID]; ok {
					bg.Game = g
				}
			}
			return bg
		}
	}
	return BracketGame{}
}

func (f *FakeDB) GetBracketGames(bracketID int) []BracketGame {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []BracketGame
	for _, bg := range f.bracketGames {
		if bg.BracketID == bracketID {
			if bg.GameID != 0 {
				if g, ok := f.games[bg.GameID]; ok {
					bg.Game = g
				}
			}
			out = append(out, bg)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Side != out[j].Side {
			return out[i].Side < out[j].Side
		}
		if out[i].Round != out[j].Round {
			return out[i].Round < out[j].Round
		}
		return out[i].Position < out[j].Position
	})
	return out
}

func (f *FakeDB) SetDivisionGameMinutes(id, minutes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.divisions[id]
	if !ok {
		return
	}
	d.GameMinutes = ClampGameMinutes(minutes)
	f.divisions[id] = d
	for gid, g := range f.games { // games carry a copy of their division
		if g.Division.ID == id {
			g.Division.GameMinutes = d.GameMinutes
			f.games[gid] = g
		}
	}
}

func (f *FakeDB) SetDivisionPhase(id int, phase string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.divisions[id]; ok {
		d.Phase = phase
		f.divisions[id] = d
	}
}

// --- Players ---

func (f *FakeDB) AddPlayer(teamID int, number, first, last, handed, position string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	f.players[id] = Player{ID: id, TeamID: teamID, Number: number, First: first, Last: last, Handed: handed, Position: position}
	return id
}

func (f *FakeDB) GetPlayersByTeamID(teamID int) []Player {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Player
	for _, p := range f.players {
		if p.TeamID == teamID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Last != out[j].Last {
			return out[i].Last < out[j].Last
		}
		return out[i].First < out[j].First
	})
	return out
}

func (f *FakeDB) GetPlayerByID(id int) (Player, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.players[id]
	return p, ok
}

func (f *FakeDB) UpdatePlayer(id int, number, first, last, handed, position string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.players[id]
	p.Number = number
	p.First = first
	p.Last = last
	p.Handed = handed
	p.Position = position
	f.players[id] = p
}

func (f *FakeDB) DeletePlayer(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.players, id)
}
