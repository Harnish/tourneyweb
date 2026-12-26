package webhandler

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Staff open the form at /tournaments/..., so both the post target and the redirect must stay out of /admin.
func TestStaffScoreStaysOutOfAdmin(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	staff := TWUser{ID: 77, Roles: []TournamentRole{{TournamentID: f.tid, Role: "staff"}}}
	if w := f.call(f.env.ScoreGame, "GET", staff, f.game.ID); strings.Contains(w.Body.String(), `action="/admin`) {
		t.Fatal("score form posts to an admin-only URL")
	}
	for prefix, want := range map[string]string{"/tournaments/1/score/games/1": "/tournaments/", "/admin/tournaments/1/games/1/score": "/admin/tournaments/"} {
		req := form("homescore", "5", "awayscore", "3")
		req.URL.Path = prefix
		req = req.WithContext(ctxWithUser(req.Context(), staff))
		w := httptest.NewRecorder()
		f.env.RecordScore(w, req, f.ps(f.game.ID))
		if loc := w.Header().Get("Location"); w.Code != 303 || !strings.HasPrefix(loc, want) {
			t.Errorf("%s: got %d to %q, want 303 to %s...", prefix, w.Code, loc, want)
		}
	}
	if g := f.cur(); !g.Scored || g.HomeScore != 5 || g.AwayScore != 3 {
		t.Fatalf("score not stored: %+v", g)
	}
	if w := f.call(f.env.ScoreGame, "GET", staff, f.game.ID); !strings.Contains(w.Body.String(), `<option value="5" selected>`) {
		t.Error("re-opening a scored game should show its current score")
	}
}

func TestUnplayedGameShowsNoScore(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	page := func() string {
		w := f.call(f.env.Games, "GET", TWUser{}, f.game.ID)
		return w.Body.String()
	}
	if b := page(); strings.Contains(b, `score">0</td>`) || !strings.Contains(b, `score">&ndash;</td>`) {
		t.Error("unplayed game should show a dash, not 0")
	}
	f.db.ScoreGame(f.game.ID, 0, 2)
	if b := page(); !strings.Contains(b, `score">0</td>`) {
		t.Error("a real 0 must still be shown")
	}
}

func TestCleanHTML(t *testing.T) {
	for _, bad := range []string{
		`<script>alert(1)</script>`, `<img src=x onerror=alert(1)>`, `<a href="javascript:alert(1)">x</a>`,
		`<iframe src="https://evil.example"></iframe>`, `<p style="position:fixed">x</p>`, `<form action="/x"><input></form>`,
	} {
		out := cleanHTML(bad)
		for _, s := range []string{"script", "onerror", "iframe", "style", "<form", "<input"} {
			if strings.Contains(out, s) {
				t.Errorf("%q kept %q: %q", bad, s, out)
			}
		}
	}
	// What the editor toolbar can produce survives unchanged.
	ok := `<h2>Rules</h2><p><strong>Bold</strong> <em>it</em> <u>under</u><br></p><ol><li>one</li><li class="ql-indent-1">two</li></ol>`
	if out := cleanHTML(ok); out != ok {
		t.Errorf("formatting changed:\n got %s\nwant %s", out, ok)
	}
	if out := cleanHTML(`<a href="https://example.com/x">x</a>`); !strings.Contains(out, `href="https://example.com/x"`) {
		t.Errorf("link lost: %s", out)
	}
}

// Every editor must load its stored text through cleanHTML: Quill puts it in the live page.
func TestEditorsLoadCleanHTML(t *testing.T) {
	for _, f := range []string{"admin/edit_extras", "admin/news_edit", "manage/news_edit", "manage/rules", "manage/edit_division"} {
		b, err := os.ReadFile("templates/" + f + ".html")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "| cleanHTML}}</textarea>") {
			t.Errorf("%s loads unsanitized HTML into the editor", f)
		}
	}
}
