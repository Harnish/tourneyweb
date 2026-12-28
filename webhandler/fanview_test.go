package webhandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/julienschmidt/httprouter"
)

func (f *entryFx) getPage(h scoreHandler, u TWUser, path string, team int) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	h(w, req.WithContext(ctxWithUser(req.Context(), u)), httprouter.Params{{Key: "tid", Value: itoa(f.tid)}, {Key: "teamid", Value: itoa(team)}})
	return w
}

func has(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, s := range wants {
		if !strings.Contains(body, s) {
			t.Errorf("missing %q in:\n%s", s, body)
		}
	}
}

func TestTeamCardNextGame(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	home, away := f.game.HomeTeam, f.game.AwayTeam
	f.db.DelGame(f.game.ID)
	now := time.Now()
	add := func(field string, in time.Duration) int {
		return f.db.AddGame(f.tid, f.did, home.ID, away.ID, field, now.Add(in), "")
	}
	other := f.db.AddTournament("Other", "Baseball", "X", "", now, "published")
	f.db.AddLocation("Field 1", "Wrong park", "", 0, 0, other)
	f.db.AddLocation("Field 1", "1 Park Rd & Main", "", 0, 0, f.tid)
	add("Field 1", 30*time.Hour)
	next := add("Field 1", 20*time.Hour)
	f.db.SetGamePlayStatus(add("Field 1", time.Hour), "cancelled")
	f.db.ScoreGame(add("Field 1", -5*time.Hour), 4, 2)
	add("Field 1", -4*time.Hour) // over, never scored

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	card := func() teamCard { return f.env.teamCard(r, f.db.ReturnTournamentByID(f.tid), f.db.ReturnTeamByID(away.ID)) }
	c := card()
	if c.Next == nil || c.Next.ID != next || c.Playing {
		t.Fatalf("next = %+v", c.Next)
	}
	if !strings.Contains(c.Next.Directions, "destination=1+Park+Rd+%26+Main") {
		t.Fatalf("directions = %q", c.Next.Directions)
	}
	if c.Rank != 2 || c.Of != 2 || c.Team.Losses != 1 || c.Ties != 0 {
		t.Fatalf("standing %d of %d, %d losses, %d ties", c.Rank, c.Of, c.Team.Losses, c.Ties)
	}
	live := add("Nowhere", -30*time.Minute)
	if c = card(); c.Next.ID != live || !c.Playing || c.Next.Directions != "" {
		t.Fatalf("in-progress game: %+v", c.Next)
	}
}

func TestZoneMovesTheClockNotTheGames(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	env := &Env{Zone: zone}
	nine := time.Date(2026, 7, 4, 9, 0, 0, 0, time.Local)
	if got := env.icsTime(nine); got != "20260704T130000Z" {
		t.Fatalf("9:00 in New York = %s", got)
	}
	if got, want := env.now().Format("2006-01-02 15:04"), time.Now().In(zone).Format("2006-01-02 15:04"); got != want {
		t.Fatalf("now = %s, want %s", got, want)
	}
}

func TestCalendarFeed(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	f.env.BaseURL = "https://games.example.com/"
	f.db.UpdateTeam(f.game.HomeTeam.ID, f.did, "Smith, Jones; Ünïted Long Name Baseball Club Of The Greater Metropolitan Area\nX-EVIL:1", "")
	g := f.cur()
	f.db.UpdateGame(g.ID, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "Field 1", time.Date(2026, 7, 4, 9, 0, 0, 0, time.Local), "")
	f.db.AddGame(f.tid, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "", time.Time{}, "") // unscheduled: left out
	f.db.SetGamePlayStatus(g.ID, "cancelled")

	w := f.getPage(f.env.TeamCalendar, TWUser{}, "/x", g.HomeTeam.ID)
	body := w.Body.String()
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/calendar") {
		t.Fatal(ct)
	}
	for _, l := range strings.Split(body, "\r\n") {
		if len(l) > 75 || strings.HasPrefix(l, "X-EVIL") || strings.Contains(l, "\n") {
			t.Errorf("bad line %q", l)
		}
	}
	unfolded := strings.ReplaceAll(body, "\r\n ", "")
	has(t, unfolded, "BEGIN:VCALENDAR\r\n", "UID:game-"+itoa(g.ID)+"@games.example.com\r\n", `SUMMARY:CANCELLED: Smith\, Jones\; Ünïted`, "STATUS:CANCELLED\r\n", "END:VCALENDAR\r\n")
	if n := strings.Count(body, "BEGIN:VEVENT"); n != 1 {
		t.Fatalf("%d events", n)
	}
}

func TestTeamPagesStayInsideTheirTournament(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	draft := f.db.AddTournament("Secret", "Baseball", "X", "", time.Now(), "draft")
	did := f.db.AddDivision(draft, "D")
	f.db.AddTeam(draft, did, "Hidden", "")
	hidden := f.db.ReturnTeamsByDivisionID(did)[0].ID
	for name, h := range map[string]scoreHandler{"page": f.env.ShowTeam, "calendar": f.env.TeamCalendar, "sheet": f.env.TeamSheet} {
		if w := f.getPage(h, TWUser{}, "/x", hidden); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	u := f.user(t, "coach")
	u.Roles = []TournamentRole{{TournamentID: draft, Role: "coach", TeamID: hidden}}
	if body := f.getPage(f.env.MyTeams, u, "/my-teams", 0).Body.String(); strings.Contains(body, "Hidden") {
		t.Error("draft tournament's team is shown")
	}
}

func TestMyTeamsListsCoachedAndFollowedOnce(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	f.db.AddFollow(f.homeCoach.ID, "team", f.game.HomeTeam.ID)
	f.db.AddFollow(f.homeCoach.ID, "team", f.game.AwayTeam.ID)
	body := f.getPage(f.env.MyTeams, f.homeCoach, "/my-teams", 0).Body.String()
	if n := strings.Count(body, "<section"); n != 2 {
		t.Fatalf("%d cards", n)
	}
	if w := f.getPage(f.env.MyTeams, TWUser{}, "/my-teams", 0); w.Code != http.StatusSeeOther {
		t.Fatalf("signed out: %d", w.Code)
	}
}

func TestLiveVersionFollowsScores(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	expire := func() { f.env.live = nil }
	v := f.env.liveVersion(f.tid)
	expire()
	if f.env.liveVersion(f.tid) != v {
		t.Fatal("changed with nothing new")
	}
	f.db.ScoreGame(f.game.ID, 3, 1)
	expire()
	if f.env.liveVersion(f.tid) == v {
		t.Fatal("score did not change it")
	}
	has(t, f.getPage(f.env.Games, TWUser{}, "/x", 0).Body.String(), `data-version="`+f.env.liveVersion(f.tid)+`"`)
}

func TestPrintScheduleFilters(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	g := f.cur()
	f.db.UpdateGame(g.ID, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "North", time.Date(2026, 7, 4, 9, 0, 0, 0, time.Local), "")
	f.db.AddGame(f.tid, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "South", time.Date(2026, 7, 5, 9, 0, 0, 0, time.Local), "")
	all := f.getPage(f.env.PrintSchedule, TWUser{}, "/x", 0).Body.String()
	has(t, all, "Saturday, July 4, 2026", "Sunday, July 5, 2026")
	south := f.getPage(f.env.PrintSchedule, TWUser{}, "/x?field=South", 0).Body.String()
	has(t, south, "Sunday, July 5, 2026")
	if strings.Contains(south, "Saturday") {
		t.Error("field filter ignored")
	}
}

func TestDivisionPageStaysInsideItsTournament(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	draft := f.db.AddTournament("Draft", "Baseball", "X", "", time.Now(), "draft")
	hidden := f.db.AddDivision(draft, "Secret")
	for did, want := range map[int]int{f.did: http.StatusOK, hidden: http.StatusNotFound, 9999: http.StatusNotFound} {
		if got := f.page(f.env.PrintDivision, TWUser{}, "/x", f.tp("did", itoa(did))).Code; got != want {
			t.Errorf("division %d: status %d, want %d", did, got, want)
		}
	}
}
