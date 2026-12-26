package webhandler

import (
	"fmt"
	"strings"

	"github.com/Harnish/tourneyweb/mydb"
)

// gameNote is one line of a notice about a game.
type gameNote struct {
	Game mydb.Game
	Text string
}

// digest collects lines per user so a change to many games sends each person one notice.
type digest struct {
	order []int
	lines map[int][]string
}

func (d *digest) add(userID int, line string) {
	if d.lines == nil {
		d.lines = map[int][]string{}
	}
	if _, ok := d.lines[userID]; !ok {
		d.order = append(d.order, userID)
	}
	d.lines[userID] = append(d.lines[userID], line)
}

// notifyTeams tells both teams' coaches (always) and followers of either team or the level (unless
// muted) about their games. The editor is skipped, nobody is told twice, and drafts stay silent.
func (me *Env) notifyTeams(t mydb.Tournament, subject, intro string, notes []gameNote, editorID int) {
	if t.Status == "draft" {
		return
	}
	roles := me.DB.GetRolesForTournament(t.ID)
	var d digest
	coach := map[int]bool{}
	follow := map[int]mydb.Follow{}
	for _, n := range notes {
		told := map[int]bool{editorID: true}
		for _, role := range roles {
			if role.Role == "coach" && (role.TeamID == n.Game.HomeTeam.ID || role.TeamID == n.Game.AwayTeam.ID) && !told[role.UserID] {
				told[role.UserID], coach[role.UserID] = true, true
				d.add(role.UserID, n.Text)
			}
		}
		for id, f := range me.DB.GameFollowers(n.Game) {
			if told[id] || me.DB.MutesFollowAlerts(id) {
				continue
			}
			follow[id] = f
			d.add(id, n.Text)
		}
	}
	link := fmt.Sprintf("/tournaments/%d/games", t.ID)
	for _, id := range d.order {
		msg := intro + strings.Join(d.lines[id], "\n")
		if !coach[id] {
			if u := me.unfollowLink(id, follow[id]); u != "" {
				msg += "\nStop these alerts: " + u
			}
		}
		me.notifyUser(id, subject, msg, link)
	}
}

// notifyCrew tells everyone still assigned to the games (umpires and extra roles).
func (me *Env) notifyCrew(subject, intro string, notes []gameNote) {
	var d digest
	for _, n := range notes {
		for id := range me.crew(n.Game.ID) {
			d.add(id, n.Text)
		}
	}
	for _, id := range d.order {
		me.notifyUser(id, subject, intro+strings.Join(d.lines[id], "\n"), "/umpire")
	}
}

// crew maps each registered user assigned to the game, and not declined, to their name.
func (me *Env) crew(gameID int) map[int]string {
	out := map[int]string{}
	for _, s := range me.DB.GameUmpires(gameID) {
		if s.UserID > 0 && s.Status != "declined" {
			out[s.UserID] = s.UserName
		}
	}
	for _, s := range me.DB.GameRoleSlots(gameID) {
		if s.UserID > 0 && s.Status != "declined" {
			out[s.UserID] = s.UserName
		}
	}
	return out
}

func movedNote(old, updated mydb.Game) gameNote {
	return gameNote{updated, "Was: " + gameLine(old) + ". Now: " + gameLine(updated) + "."}
}

// notifyReschedule tells teams and followers that one game moved; nothing when neither the start
// instant nor the field changed.
func (me *Env) notifyReschedule(old, updated mydb.Game, editorID int) {
	if old.Start.Equal(updated.Start) && old.Location == updated.Location {
		return
	}
	t := me.DB.ReturnTournamentByID(updated.TournamentID)
	me.notifyTeams(t, "Game rescheduled", "", []gameNote{movedNote(old, updated)}, editorID)
}
