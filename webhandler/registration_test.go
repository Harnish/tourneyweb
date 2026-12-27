package webhandler

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
	"github.com/julienschmidt/httprouter"
)

func (f *entryFx) user(t *testing.T, name string) TWUser {
	t.Helper()
	u, err := f.db.CreateUser(name+"@x.com", name, "h", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	return TWUser{ID: u.ID, Name: name}
}

func (f *entryFx) postReg(h scoreHandler, u TWUser, rid int, kv ...string) *httptest.ResponseRecorder {
	req := form(kv...)
	w := httptest.NewRecorder()
	h(w, req.WithContext(ctxWithUser(req.Context(), u)), httprouter.Params{{Key: "tid", Value: strconv.Itoa(f.tid)}, {Key: "rid", Value: strconv.Itoa(rid)}})
	return w
}

func (f *entryFx) enter(u TWUser, team string, more ...string) *httptest.ResponseRecorder {
	return f.postReg(f.env.RegisterTeam, u, 0, append([]string{"division", strconv.Itoa(f.did), "team", team, "coach", "Coach"}, more...)...)
}

func (f *entryFx) open(teamCap int) {
	f.db.SetDivisionRegistration(mydb.RegSettings{DivisionID: f.did, Open: true, TeamCap: teamCap})
}

func TestRegistrationCapHoldsUnderConcurrentRequests(t *testing.T) {
	f := entryFixture(t) // the division starts with 2 teams
	defer f.restore()
	f.open(4)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		u := f.user(t, fmt.Sprint("c", i))
		wg.Add(1)
		go func() { defer wg.Done(); f.enter(u, u.Name) }()
	}
	wg.Wait()
	n := map[string]int{}
	for _, r := range f.db.Registrations(f.tid) {
		n[r.Status]++
	}
	if n[mydb.RegPending] != 2 || n[mydb.RegWaitlisted] != 6 {
		t.Fatalf("%v", n)
	}
	if got := count(f.subjects(f.director), "New team registration"); got != 8 {
		t.Fatalf("director got %d notices", got)
	}
}

func TestWaitlistKeepsItsPlaceWhenASpotOpens(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	f.open(3)
	a, b, c := f.user(t, "a"), f.user(t, "b"), f.user(t, "c")
	f.enter(a, "First")
	f.enter(b, "Second")
	first := f.db.Registrations(f.tid)[0].ID
	if w := f.postReg(f.env.WithdrawRegistration, b, first); w.Code != http.StatusNotFound {
		t.Fatalf("withdrew someone else's team: %d", w.Code)
	}
	if w := f.postReg(f.env.WithdrawRegistration, a, first); w.Code != http.StatusSeeOther {
		t.Fatalf("%d", w.Code)
	}
	f.enter(c, "Third")
	if r := f.db.Registrations(f.tid)[2]; r.Status != mydb.RegWaitlisted {
		t.Fatalf("newcomer jumped the waitlist: %s", r.Status)
	}
}

func TestApproveCreatesTeamOnceAndRespectsCap(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	f.open(3)
	a, b := f.user(t, "a"), f.user(t, "b")
	f.enter(a, "Owls")
	f.enter(b, "Bears")
	regs := f.db.Registrations(f.tid)
	act := func(id int, action string) int {
		return f.postReg(f.env.ManageRegistrationDecide, f.boss(), id, "action", action).Code
	}
	if c := act(regs[0].ID, "approve"); c != http.StatusSeeOther {
		t.Fatalf("%d", c)
	}
	if c := act(regs[1].ID, "approve"); c != http.StatusConflict {
		t.Fatalf("approved past the limit: %d", c)
	}
	if n := len(f.db.ReturnTeamsByDivisionID(f.did)); n != 3 {
		t.Fatalf("%d teams", n)
	}
	if s := f.subjects(a.ID); len(s) != 1 || s[0] != "Your team is in" {
		t.Fatalf("%v", s)
	}
	act(regs[1].ID, "decline")
	act(regs[1].ID, "paid")
	if r := f.db.Registrations(f.tid)[1]; r.Status != mydb.RegDeclined || !r.Paid {
		t.Fatalf("%+v", r)
	}
	other := f.db.AddTournament("T2", "baseball", "L", "", time.Now(), "published")
	id, _ := f.db.AddRegistration(mydb.Registration{TournamentID: other, UserID: a.ID, Status: mydb.RegPending})
	if c := act(id, "approve"); c != http.StatusNotFound {
		t.Fatalf("decided another tournament's registration: %d", c)
	}
}

func TestRegistrationRefusals(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	u := f.user(t, "u")
	refuse := func(why string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusBadRequest || len(f.db.Registrations(f.tid)) != 0 {
			t.Fatalf("%s: %d", why, w.Code)
		}
	}
	refuse("closed", f.enter(u, "Owls"))
	f.db.SetDivisionRegistration(mydb.RegSettings{DivisionID: f.did, Open: true, Deadline: time.Now().AddDate(0, 0, -1)})
	refuse("past deadline", f.enter(u, "Owls"))
	f.db.SetDivisionRegistration(mydb.RegSettings{DivisionID: f.did, Open: true, Deadline: time.Now()})
	refuse("no team name", f.enter(u, " "))
	f.db.SetRegistrationText(f.tid, "", "Play at your own risk")
	refuse("unsigned waiver", f.enter(u, "Owls", "waiver_version", waiverVersion("Play at your own risk")))
	refuse("old waiver", f.enter(u, "Owls", "waiver_version", waiverVersion("older"), "waiver_accept", "1", "waiver_name", "U"))
	if w := f.enter(TWUser{}, "Owls"); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
		t.Fatalf("logged out: %d", w.Code)
	}
	signed := []string{"waiver_version", waiverVersion("Play at your own risk"), "waiver_accept", "1", "waiver_name", "U Ser"}
	if w := f.enter(u, "Owls", signed...); w.Code != http.StatusSeeOther {
		t.Fatalf("last day must still work: %d", w.Code)
	}
	if r := f.db.Registrations(f.tid)[0]; r.WaiverName != "U Ser" || r.WaiverText != "Play at your own risk" {
		t.Fatalf("%+v", r)
	}
	if w := f.enter(u, "owls", signed...); w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate accepted: %d", w.Code)
	}
}

func (f *entryFx) upload(csv string, create bool) *httptest.ResponseRecorder {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	p, _ := m.CreateFormFile("file", "teams.csv")
	p.Write([]byte(csv))
	if create {
		m.WriteField("create", "1")
	}
	m.Close()
	req := httptest.NewRequest("POST", "/x", &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	f.env.ManageImportTeams(w, req.WithContext(ctxWithUser(req.Context(), f.boss())), f.ps(0))
	return w
}

func TestImportTeams(t *testing.T) {
	f := entryFixture(t) // 10U already has teams A and B
	defer f.restore()
	teams := func() int { return len(f.db.ReturnTeamsByTournamentID(f.tid)) }
	for name, bad := range map[string]string{
		"no team column":   "division,coach\n10U,Sam\n",
		"missing name":     "division,team\n10U,Owls\n10U,\n",
		"unknown division": "division,team\n10U,Owls\n14U,Bears\n",
		"broken quotes":    "division,team\n10U,\"Owls\n",
		"empty":            "",
	} {
		if w := f.upload(bad, false); w.Code != http.StatusBadRequest || teams() != 2 {
			t.Fatalf("%s: %d, %d teams", name, w.Code, teams())
		}
	}
	good := "\ufeffDivision,Team,Coach\n10u,a,Dup\n10U,Owls,Sam\n14U,\"Bears, Red\",\n,,\n"
	w := f.upload(good, true)
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "added=2&skipped=1") || teams() != 4 {
		t.Fatalf("%d %s, %d teams", w.Code, w.Header().Get("Location"), teams())
	}
	if f.upload(good, true); teams() != 4 || len(f.db.ReturnDivisions(f.tid)) != 2 {
		t.Fatal("importing twice must change nothing")
	}
}

func TestDivisionWithRegistrationsIsKept(t *testing.T) {
	f := entryFixture(t)
	defer f.restore()
	f.open(0)
	f.enter(f.user(t, "u"), "Owls")
	req := form()
	w := httptest.NewRecorder()
	f.env.ManageDivisionDelete(w, req.WithContext(ctxWithUser(req.Context(), f.boss())),
		httprouter.Params{{Key: "tid", Value: strconv.Itoa(f.tid)}, {Key: "did", Value: strconv.Itoa(f.did)}})
	if w.Code != http.StatusConflict || f.db.ReturnDivisionByID(f.did).ID == 0 {
		t.Fatalf("%d", w.Code)
	}
}
