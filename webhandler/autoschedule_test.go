package webhandler

import (
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

func schedOpts(fields ...string) scheduleOptions {
	d := time.Date(2026, 7, 11, 0, 0, 0, 0, time.Local)
	return scheduleOptions{Fields: fields, First: d, Last: d.AddDate(0, 0, 1), Open: 8 * 60, Close: 18 * 60, Length: 90 * time.Minute, Rest: 30 * time.Minute}
}

// Whatever the shape, nothing is double-booked, rest and hours hold, and no game is lost.
func TestPlaceGamesInvariants(t *testing.T) {
	div := mydb.Division{ID: 9, GameMinutes: 120}
	for n := 2; n <= 12; n++ {
		for _, fields := range [][]string{{""}, {"F1"}, {"F1", "F2", "F3"}} {
			opt := schedOpts(fields...)
			busy := []mydb.Game{
				{ID: 1, Division: div, HomeTeam: mydb.Team{ID: 1}, AwayTeam: mydb.Team{ID: 99}, Location: " f1 ", Start: opt.First.Add(9 * time.Hour)},
				{ID: 2, HomeTeam: mydb.Team{ID: 1}, AwayTeam: mydb.Team{ID: 2}}, // no start time: ignored
			}
			specs := roundRobinSpecs(makeTeams(n), 0, false)
			placed, left := placeGames(specs, busy, opt)
			if len(placed)+len(left) != n*(n-1)/2 {
				t.Fatalf("n=%d: %d placed + %d left", n, len(placed), len(left))
			}
			all := append([]mydb.Game(nil), busy...)
			for i, p := range placed {
				end := p.Start.Add(opt.Length)
				if m := p.Start.Hour()*60 + p.Start.Minute(); m < opt.Open || end.Hour()*60+end.Minute() > opt.Close || end.Day() != p.Start.Day() {
					t.Fatalf("n=%d outside hours: %v", n, p.Start)
				}
				if c := gameConflicts(all, p.homeTeamID, p.awayTeamID, p.Field, p.Start, opt.Length, 0); len(c) > 0 {
					t.Fatalf("n=%d %v: %v", n, fields, c)
				}
				// Padding the game by the rest on both sides must still touch neither team.
				if c := gameConflicts(all, p.homeTeamID, p.awayTeamID, "", p.Start.Add(-opt.Rest), opt.Length+2*opt.Rest, 0); len(c) > 0 {
					t.Fatalf("n=%d rest broken: %v", n, c)
				}
				all = append(all, mydb.Game{ID: 100 + i, Division: mydb.Division{GameMinutes: 90}, HomeTeam: mydb.Team{ID: p.homeTeamID}, AwayTeam: mydb.Team{ID: p.awayTeamID}, Location: p.Field, Start: p.Start})
			}
		}
	}
}

func TestPlaceGamesUsesFieldsInParallelAndReportsLeftovers(t *testing.T) {
	opt := schedOpts("F1", "F2")
	opt.Rest, opt.Last = 0, opt.First
	placed, left := placeGames(roundRobinSpecs(makeTeams(4), 0, false), nil, opt)
	if len(left) != 0 || !placed[5].Start.Equal(opt.First.Add(11*time.Hour)) {
		t.Fatalf("6 games on 2 fields should fill 3 slots: left %d, last %v", len(left), placed[len(placed)-1].Start)
	}
	opt.Close = opt.Open + 90 // one slot
	if placed, left = placeGames(roundRobinSpecs(makeTeams(4), 0, false), nil, opt); len(placed) != 2 || len(left) != 4 {
		t.Fatalf("one slot: placed %d left %d", len(placed), len(left))
	}
}

// One field is taken early, so a plain greedy pass strands the last slot; 3 of 6 games do fit.
func TestPlaceGamesRecoversFromBadFirstPick(t *testing.T) {
	opt := schedOpts("F1", "F2")
	opt.Rest, opt.Last, opt.Close = 0, opt.First, opt.Open+180
	busy := []mydb.Game{{ID: 1, HomeTeam: mydb.Team{ID: 98}, AwayTeam: mydb.Team{ID: 99}, Location: "F1", Start: opt.First.Add(7 * time.Hour)}}
	if placed, _ := placeGames(roundRobinSpecs(makeTeams(4), 0, false), busy, opt); len(placed) != 3 {
		t.Fatalf("placed %d, want 3", len(placed))
	}
}

func TestGameConflicts(t *testing.T) {
	at := time.Date(2026, 7, 11, 10, 0, 0, 0, time.Local)
	g := []mydb.Game{{ID: 5, Division: mydb.Division{GameMinutes: 60}, HomeTeam: mydb.Team{ID: 1, Name: "A"}, AwayTeam: mydb.Team{ID: 2, Name: "B"}, Location: "Field 1", Start: at}}
	for _, c := range []struct {
		name       string
		home, away int
		field      string
		start      time.Time
		skip, want int
	}{
		{"same field", 3, 4, "field 1", at.Add(30 * time.Minute), 0, 1},
		{"same team other field", 1, 4, "Field 2", at, 0, 1},
		{"field and both teams", 2, 1, "Field 1", at, 0, 3},
		{"back to back", 1, 2, "Field 1", at.Add(time.Hour), 0, 0},
		{"long new game runs into it", 3, 4, "Field 1", at.Add(-89 * time.Minute), 0, 1},
		{"no field chosen", 3, 4, "", at, 0, 0},
		{"no time set", 1, 2, "Field 1", time.Time{}, 0, 0},
		{"the game itself", 1, 2, "Field 1", at, 5, 0},
	} {
		if got := gameConflicts(g, c.home, c.away, c.field, c.start, 90*time.Minute, c.skip); len(got) != c.want {
			t.Errorf("%s: %v, want %d", c.name, got, c.want)
		}
	}
}

var hiddenGame = regexp.MustCompile(`name="game" value="([^"]+)"`)

func (f *slotFx) generate(v url.Values) *httptest.ResponseRecorder {
	path := "/tournaments/" + strconv.Itoa(f.tid) + "/manage/divisions/" + strconv.Itoa(f.did) + "/games/generate"
	req := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.env.ManageGenerateGames(w, req, httprouter.Params{{Key: "tid", Value: strconv.Itoa(f.tid)}, {Key: "did", Value: strconv.Itoa(f.did)}})
	return w
}

func TestGeneratePreviewThenSaveOnce(t *testing.T) {
	f := newSlotFx(t)
	defer f.restore()
	f.db.AddTeam(f.tid, f.did, "C, the <third>", "")
	f.db.AddTeam(f.tid, f.did, "D", "")
	settings := url.Values{"first_day": {"2026-07-11"}, "day_start": {"08:00"}, "day_end": {"20:00"}, "game_minutes": {"90"}, "field": {"Field 1", "Field 2"}, "field_names": {"Back, lot"}}
	w := f.generate(settings)
	if w.Code != 200 || len(f.db.AllGames(f.tid)) != 1 {
		t.Fatalf("preview: %d, games stored %d (want the 1 existing)", w.Code, len(f.db.AllGames(f.tid)))
	}
	save := url.Values{"game_minutes": {"90"}}
	for _, m := range hiddenGame.FindAllStringSubmatch(w.Body.String(), -1) {
		save.Add("game", m[1])
	}
	if len(save["game"]) != 6 {
		t.Fatalf("previewed %d games, want 6", len(save["game"]))
	}
	w = f.generate(save)
	if w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "/games/new") || len(f.db.AllGames(f.tid)) != 7 {
		t.Fatalf("save: %d %q, %d games", w.Code, w.Header().Get("Location"), len(f.db.AllGames(f.tid)))
	}
	if n := f.db.ReturnDivisionByID(f.did).GameMinutes; n != 90 {
		t.Errorf("game length not remembered: %d", n)
	}
	if w = f.generate(save); w.Code != 409 || len(f.db.AllGames(f.tid)) != 7 {
		t.Fatalf("double submit: %d, %d games", w.Code, len(f.db.AllGames(f.tid)))
	}
	// Team 1's rival from another division cannot be smuggled into the confirmation.
	od := f.db.AddDivision(f.tid, "12U")
	f.db.AddTeam(f.tid, od, "Z", "")
	z := f.db.ReturnTeamsByDivisionID(od)[0].ID
	bad := url.Values{"game_minutes": {"90"}, "game": {strconv.Itoa(f.game.HomeTeam.ID) + "," + strconv.Itoa(z) + ",0,1800000000,F"}}
	if w = f.generate(bad); w.Code != 400 || len(f.db.AllGames(f.tid)) != 7 {
		t.Fatalf("foreign team: %d", w.Code)
	}
}

func TestGenerateRejectsBadSettings(t *testing.T) {
	f := newSlotFx(t)
	defer f.restore()
	good := map[string]string{"first_day": "2026-07-11", "last_day": "2026-07-12", "day_start": "08:00", "day_end": "20:00", "game_minutes": "90", "rest_minutes": "0"}
	for k, v := range map[string]string{"first_day": "", "last_day": "2026-07-01", "day_end": "07:00", "game_minutes": "0", "rest_minutes": "-5"} {
		form := url.Values{}
		for gk, gv := range good {
			form.Set(gk, gv)
		}
		form.Set(k, v)
		if w := f.generate(form); w.Code != 400 {
			t.Errorf("%s=%q: got %d want 400", k, v, w.Code)
		}
	}
}

func TestManualGameConflictNeedsConfirmation(t *testing.T) {
	f := newSlotFx(t)
	defer f.restore()
	ps := httprouter.Params{{Key: "tid", Value: strconv.Itoa(f.tid)}, {Key: "gid", Value: strconv.Itoa(f.game.ID)}}
	kv := []string{"divisionid", strconv.Itoa(f.did), "hometeam", strconv.Itoa(f.game.HomeTeam.ID), "awayteam", strconv.Itoa(f.game.AwayTeam.ID),
		"location", "Field 1", "datetime", f.game.Start.Add(30 * time.Minute).Format(dateTimeLocal)}
	w := httptest.NewRecorder()
	f.env.ManageCreateGameSubmit(w, form(kv...), ps)
	if b := w.Body.String(); w.Code != 409 || len(f.db.AllGames(f.tid)) != 1 || !strings.Contains(b, "Field 1 is already in use") || !strings.Contains(b, `name="location" value="Field 1"`) {
		t.Fatalf("want a warning that repeats the form: %d %s", w.Code, b)
	}
	w = httptest.NewRecorder()
	f.env.ManageCreateGameSubmit(w, form(append(kv, "confirm_conflicts", "1")...), ps)
	if w.Code != 303 || len(f.db.AllGames(f.tid)) != 2 {
		t.Fatalf("save anyway: %d, %d games", w.Code, len(f.db.AllGames(f.tid)))
	}
	// Re-saving a clashing game without moving it does not nag; moving it still warns.
	kv[9] = f.game.Start.Format(dateTimeLocal)
	w = httptest.NewRecorder()
	f.env.ManageEditGame(w, form(kv...), ps)
	if w.Code != 303 {
		t.Errorf("unmoved edit: %d", w.Code)
	}
	kv[9] = f.game.Start.Add(15 * time.Minute).Format(dateTimeLocal)
	w = httptest.NewRecorder()
	f.env.ManageEditGame(w, form(kv...), ps)
	if w.Code != 409 || !f.db.ReturnGameByID(f.game.ID).Start.Equal(f.game.Start) {
		t.Errorf("moved edit: %d", w.Code)
	}
}
