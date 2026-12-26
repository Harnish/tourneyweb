package mydb_test

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
)

func checkPlayStatus(t *testing.T, d mydb.DB) {
	stamp := fmt.Sprint(time.Now().UnixNano())
	tid := d.AddTournament("PS "+stamp, "baseball", "L", "", time.Now(), "published")
	did := d.AddDivision(tid, "10U")
	d.AddTeam(tid, did, "A", "")
	d.AddTeam(tid, did, "B", "")
	tm := d.ReturnTeamsByDivisionID(did)
	start := time.Now().Add(24 * time.Hour).Truncate(time.Minute)
	gid := d.AddGame(tid, did, tm[0].ID, tm[1].ID, "F", start, "")
	ump, err := d.CreateUser("ps"+stamp+"@example.com", "Ump", "h", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	d.SetUmpireProfile(ump.ID, true, "")
	if err := d.AssignUmpire(gid, 1, ump.ID, ""); err != nil {
		t.Fatal(err)
	}
	want := func(step, status string) {
		t.Helper()
		if g := d.ReturnGameByID(gid); g.PlayStatus != status {
			t.Errorf("%s: status %q, want %q", step, g.PlayStatus, status)
		}
	}
	save := func(field string, at time.Time) {
		d.UpdateGame(gid, did, tm[0].ID, tm[1].ID, field, at, "")
	}
	want("new game", "")
	if !d.UmpireConflict(ump.ID, start, 0) {
		t.Error("a scheduled game blocks its umpire")
	}
	d.SetGamePlayStatus(gid, mydb.Postponed)
	want("postpone", mydb.Postponed)
	if d.UmpireConflict(ump.ID, start, 0) {
		t.Error("a postponed game frees its umpire")
	}
	save("F2", start)
	want("same time, new field", mydb.Postponed)
	save("F2", start.Add(time.Hour))
	want("new time", "")
	if g := d.ReturnGameByID(gid); !g.Start.Equal(start.Add(time.Hour)) || g.Location != "F2" {
		t.Errorf("edit not saved: %v %q", g.Start, g.Location)
	}
	d.SetGamePlayStatus(gid, mydb.Cancelled)
	save("F2", start)
	want("cancelled stays cancelled", mydb.Cancelled)
	d.ScoreGame(gid, 3, 2)
	want("a score means it was played", "")
}

func TestPlayStatus(t *testing.T) { checkPlayStatus(t, mydb.NewFakeDB()) }

func TestPlayStatusPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	checkPlayStatus(t, mydb.New(url, false))
}
