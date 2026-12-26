package mydb_test

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Harnish/tourneyweb/mydb"
)

func checkGameMinutes(t *testing.T, d mydb.DB) {
	tid := d.AddTournament(fmt.Sprint("GM ", time.Now().UnixNano()), "baseball", "L", "", time.Now(), "published")
	did := d.AddDivision(tid, "10U")
	if n := d.ReturnDivisionByID(did).GameMinutes; n != 120 {
		t.Errorf("default %d, want 120", n)
	}
	d.AddTeam(tid, did, "A", "")
	d.AddTeam(tid, did, "B", "")
	tm := d.ReturnTeamsByDivisionID(did)
	gid := d.AddGame(tid, did, tm[0].ID, tm[1].ID, "F", time.Now(), "")
	for in, want := range map[int]int{75: 75, 1: mydb.MinGameMinutes, 9999: mydb.MaxGameMinutes} {
		d.SetDivisionGameMinutes(did, in)
		if a, b := d.ReturnDivisions(tid)[0].GameMinutes, d.ReturnGameByID(gid).Division.GameMinutes; a != want || b != want {
			t.Errorf("set %d: division %d, game's division %d, want %d", in, a, b, want)
		}
	}
}

func TestGameMinutes(t *testing.T) { checkGameMinutes(t, mydb.NewFakeDB()) }

func TestGameMinutesPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	checkGameMinutes(t, mydb.New(url, false))
}
