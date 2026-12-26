package webhandler

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
)

func (f *entryFx) boss() TWUser {
	return TWUser{ID: f.director, Roles: []TournamentRole{{TournamentID: f.tid, Role: "director"}}}
}

func (f *entryFx) gameDay(t *testing.T, code int, kv ...string) string {
	t.Helper()
	w := f.call(f.env.ManageGameDay, "POST", f.boss(), 0, kv...)
	if w.Code != code {
		t.Fatalf("got %d, want %d: %s", w.Code, code, w.Body.String())
	}
	return w.Body.String()
}

func TestPostponeNotifiesOnceAndFreesTheField(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	fan := f.follower(t, "fan", "division", f.did)
	f.db.AssignUmpire(f.game.ID, 1, f.ann, "")
	id := strconv.Itoa(f.game.ID)
	f.gameDay(t, http.StatusSeeOther, "action", "postpone", "game", id, "reason", "Lightning")
	g := f.cur()
	if g.PlayStatus != mydb.Postponed {
		t.Fatalf("status %q", g.PlayStatus)
	}
	for _, u := range []int{f.homeCoach.ID, f.awayCoach.ID, fan, f.ann} {
		n := f.db.ListNotifications(u, 10)
		if len(n) != 1 || n[0].Subject != "Game postponed" || !strings.HasPrefix(n[0].Message, "Lightning\n") {
			t.Fatalf("user %d: %+v", u, n)
		}
	}
	if c := gameConflicts(f.db.AllGames(f.tid), g.HomeTeam.ID, g.AwayTeam.ID, g.Location, g.Start, time.Hour, 0); len(c) != 0 {
		t.Fatalf("a postponed game still blocks: %v", c)
	}
	if err := f.coachReport(f.homeCoach, "coach_home", 7, 3); err != ErrGameOff {
		t.Fatalf("coach scored a postponed game: %v", err)
	}
	f.gameDay(t, http.StatusSeeOther, "action", "postpone", "game", id) // no change, so no second notice
	if n := f.subjects(f.homeCoach.ID); len(n) != 1 {
		t.Fatalf("repeat notified again: %v", n)
	}
	if w := f.call(f.env.ManageGameDay, "GET", f.boss(), 0); w.Code != 200 || !strings.Contains(w.Body.String(), "Postponed") {
		t.Fatalf("page: %d", w.Code)
	}
}

func TestShiftManyGamesSendsOneNoticeAndReconfirmsUmpires(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	g := f.cur()
	second := f.db.AddGame(f.tid, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "Field 1", g.Start.Add(2*time.Hour), "")
	f.db.AssignUmpire(g.ID, 1, f.ann, "")
	f.db.RespondUmpireSlot(g.ID, 1, f.ann, true)
	req := form("action", "shift", "minutes", "30", "game", strconv.Itoa(g.ID))
	req.ParseForm()
	req.PostForm.Add("game", strconv.Itoa(second))
	w := f.serveGameDay(req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("games shifted together must not clash: %d %s", w.Code, w.Body.String())
	}
	if !f.cur().Start.Equal(g.Start.Add(30*time.Minute)) || !f.db.ReturnGameByID(second).Start.Equal(g.Start.Add(150*time.Minute)) {
		t.Fatal("not shifted")
	}
	n := f.db.ListNotifications(f.homeCoach.ID, 10)
	if len(n) != 1 || n[0].Subject != "Games rescheduled" || strings.Count(n[0].Message, "Now: ") != 2 {
		t.Fatalf("%+v", n)
	}
	if s := f.db.GameUmpires(g.ID)[0].Status; s != "pending" {
		t.Fatalf("umpire must re-confirm, status %s", s)
	}
}

func TestShiftOntoAnotherGameWarnsFirst(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	g := f.cur()
	f.db.AddGame(f.tid, f.did, g.HomeTeam.ID, g.AwayTeam.ID, "Field 1", g.Start.Add(2*time.Hour), "")
	kv := []string{"action", "shift", "minutes", "60", "game", strconv.Itoa(g.ID)}
	f.gameDay(t, http.StatusConflict, kv...)
	if !f.cur().Start.Equal(g.Start) || len(f.subjects(f.homeCoach.ID)) != 0 {
		t.Fatal("a warning must change and send nothing")
	}
	f.gameDay(t, http.StatusSeeOther, append(kv, "confirm_conflicts", "1")...)
	if f.cur().Start.Equal(g.Start) {
		t.Fatal("confirmed shift not saved")
	}
}

func TestGameDaySkipsPlayedAndForeignGames(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	other := f.db.AddTournament("T2", "baseball", "L", "", time.Now(), "published")
	od := f.db.AddDivision(other, "X")
	f.db.AddTeam(other, od, "C", "")
	f.db.AddTeam(other, od, "D", "")
	tm := f.db.ReturnTeamsByDivisionID(od)
	foreign := f.db.AddGame(other, od, tm[0].ID, tm[1].ID, "F", time.Now(), "")
	f.db.ScoreGame(f.game.ID, 4, 2)
	for _, id := range []int{f.game.ID, foreign} {
		f.gameDay(t, http.StatusSeeOther, "action", "cancel", "game", strconv.Itoa(id))
		if s := f.db.ReturnGameByID(id).PlayStatus; s != "" {
			t.Fatalf("game %d became %q", id, s)
		}
	}
	f.gameDay(t, http.StatusBadRequest, "action", "shift", "minutes", "9999", "game", "1")
	f.gameDay(t, http.StatusBadRequest, "action", "explode", "game", "1")
	f.gameDay(t, http.StatusBadRequest, "action", "cancel")
}

func TestMessageReachesOnlyTheChosenDivision(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	d2 := f.db.AddDivision(f.tid, "12U")
	f.db.AddTeam(f.tid, d2, "Z", "")
	z := f.db.ReturnTeamsByDivisionID(d2)[0]
	zc, _ := f.db.CreateUser("z@x.com", "Z", "h", "", true, false)
	f.db.AssignRole(zc.ID, f.tid, "coach", z.ID)
	fan := f.follower(t, "fan", "division", f.did)
	send := func(kv ...string) int {
		return f.call(f.env.ManageMessage, "POST", f.boss(), 0, kv...).Code
	}
	if c := send("division", strconv.Itoa(f.did), "subject", "Parking", "body", "Use <b>lot B</b>", "news", "1"); c != http.StatusSeeOther {
		t.Fatalf("%d", c)
	}
	if len(f.subjects(f.homeCoach.ID)) != 1 || len(f.subjects(zc.ID)) != 0 || len(f.subjects(fan)) != 0 {
		t.Fatal("wrong recipients")
	}
	news := f.db.GetTournamentNews(f.tid)
	if len(news) != 1 || strings.Contains(news[0].Body, "<b>") {
		t.Fatalf("news must be posted as plain text: %+v", news)
	}
	send("division", "0", "subject", "All", "body", "Hi", "followers", "1")
	if len(f.subjects(zc.ID)) != 1 || len(f.subjects(fan)) != 1 || len(f.subjects(f.homeCoach.ID)) != 2 {
		t.Fatal("all-division message missed someone")
	}
	if send("division", "9999", "subject", "a", "body", "b") != http.StatusBadRequest || send("division", "0", "subject", "", "body", "b") != http.StatusBadRequest {
		t.Fatal("bad input accepted")
	}
	f.emails()
}

func (f *entryFx) serveGameDay(req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.env.ManageGameDay(w, req.WithContext(ctxWithUser(req.Context(), f.boss())), f.ps(0))
	return w
}
