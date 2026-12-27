package mydb_test

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
)

func checkRegistration(t *testing.T, d mydb.DB) {
	stamp := fmt.Sprint(time.Now().UnixNano())
	tid := d.AddTournament("RG "+stamp, "baseball", "L", "", time.Now(), "published")
	did := d.AddDivision(tid, "10U")
	if s := d.DivisionRegistration(did); s.Open || s.TeamCap != 0 || !s.Deadline.IsZero() {
		t.Errorf("registration must start closed: %+v", s)
	}
	day := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	d.SetDivisionRegistration(mydb.RegSettings{DivisionID: did, Open: true, Deadline: day, TeamCap: 8, FeeCents: 35000})
	if s := d.DivisionRegistration(did); !s.Open || s.TeamCap != 8 || s.FeeCents != 35000 || s.Deadline.Format("2006-01-02") != "2027-03-01" {
		t.Errorf("settings: %+v", s)
	}
	d.SetDivisionRegistration(mydb.RegSettings{DivisionID: did, Open: true})
	if s := d.DivisionRegistration(did); !s.Deadline.IsZero() {
		t.Errorf("deadline not cleared: %v", s.Deadline)
	}
	d.SetRegistrationText(tid, "Pay by check", "I accept")
	if i, w := d.RegistrationText(tid); i != "Pay by check" || w != "I accept" {
		t.Errorf("text %q %q", i, w)
	}
	mk := func(name string) int {
		u, err := d.CreateUser(name+stamp+"@example.com", name, "h", "", true, false)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	coach, boss := mk("coach"), mk("boss")
	d.AssignRole(boss, tid, "director", 0)
	add := func(uid int, team, status string) int {
		id, err := d.AddRegistration(mydb.Registration{TournamentID: tid, DivisionID: did, UserID: uid, TeamName: team, CoachName: "C", Status: status, WaiverName: "C", WaiverText: "I accept"})
		if err != nil || id == 0 {
			t.Fatal(id, err)
		}
		return id
	}
	r1, r2 := add(coach, "Owls", mydb.RegPending), add(boss, "Bears", mydb.RegWaitlisted)
	teamID, err := d.ApproveRegistration(r1)
	if err != nil {
		t.Fatal(err)
	}
	if tm := d.ReturnTeamByID(teamID); tm.Name != "Owls" || tm.Coach != "C" || tm.Division.ID != did || tm.TournamentID != tid {
		t.Errorf("team %+v", tm)
	}
	if ro := d.GetRolesForUser(coach); len(ro) != 1 || ro[0].Role != "coach" || ro[0].TeamID != teamID {
		t.Errorf("coach roles %+v", ro)
	}
	if _, err := d.ApproveRegistration(r1); err != mydb.ErrRegistrationDecided {
		t.Errorf("second approval: %v", err)
	}
	if n := len(d.ReturnTeamsByDivisionID(did)); n != 1 {
		t.Errorf("%d teams after a repeated approval", n)
	}
	if _, err := d.ApproveRegistration(r2); err != nil {
		t.Error(err)
	}
	if ro := d.GetRolesForUser(boss); len(ro) != 1 || ro[0].Role != "director" {
		t.Errorf("approving a director's team must not demote them: %+v", ro)
	}
	if d.CloseRegistration(r1, mydb.RegWithdrawn) {
		t.Error("an approved request can't be withdrawn")
	}
	r3 := add(coach, "Cubs", mydb.RegPending)
	if !d.CloseRegistration(r3, mydb.RegDeclined) {
		t.Error("decline failed")
	}
	d.SetRegistrationPaid(r1, true)
	d.DelTeam(teamID)
	regs := d.Registrations(tid)
	if len(regs) != 3 || !regs[0].Paid || regs[0].TeamID != 0 || regs[0].WaiverText != "I accept" || regs[0].UserEmail == "" || regs[2].Status != mydb.RegDeclined {
		t.Errorf("%+v", regs)
	}
	if d.ReturnTeamByID(teamID).ID != 0 || len(d.GetRolesForUser(coach)) != 0 {
		t.Error("deleting a team must work when it has a coach, and drop that role")
	}
}

func TestRegistration(t *testing.T) { checkRegistration(t, mydb.NewFakeDB()) }

func TestRegistrationPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	checkRegistration(t, mydb.New(url, false))
}
