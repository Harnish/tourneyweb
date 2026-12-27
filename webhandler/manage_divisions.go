package webhandler

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/julienschmidt/httprouter"
	"github.com/Harnish/tourneyweb/mydb"
)

func (me *Env) ManageDivisions(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		name := r.FormValue("divisionname")
		if name == "" {
			http.Error(w, "Division name required", http.StatusBadRequest)
			return
		}
		divID := me.DB.AddDivision(t.ID, name)
		if len(t.DefaultRankingCriteria) > 0 {
			me.DB.UpdateDivision(divID, name, t.DefaultRankingCriteria)
		}
		http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions", t.ID), http.StatusSeeOther)
		return
	}
	divisions := me.DB.ReturnDivisions(t.ID)
	brackets := make(map[int]mydb.Bracket)
	canDoubleElim := make(map[int]bool)
	for _, d := range divisions {
		if d.Phase == "bracket" {
			b := me.DB.GetBracketByDivisionID(d.ID)
			if b.ID != 0 {
				brackets[d.ID] = b
			}
		} else {
			canDoubleElim[d.ID] = isPowerOfTwo(len(me.DB.ReturnTeamsByDivisionID(d.ID)))
		}
	}
	me.render(w, "manageDivisions", manageDivisionsData{
		baseData:      newBaseWithTournament(r, t),
		Divisions:     divisions,
		Brackets:      brackets,
		CanDoubleElim: canDoubleElim,
		DisableDelete: me.DisableDelete,
	})
}

func (me *Env) ManageDivisionEdit(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(ps.ByName("did"))
	if err != nil {
		slog.Error("ManageDivisionEdit bad ID", "err", err)
		http.Error(w, "Bad Division ID", http.StatusBadRequest)
		return
	}
	division := me.DB.ReturnDivisionByID(did)
	if division.ID == 0 || division.TournamentID != t.ID {
		http.Error(w, "Division not found", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost {
		name := r.FormValue("name")
		if name == "" {
			http.Error(w, "Division name required", http.StatusBadRequest)
			return
		}
		payCents, payPresent := 0, false
		if vals, ok := r.Form["pay_per_game"]; ok && len(vals) > 0 {
			var err error
			if payCents, err = parseCents(vals[0]); err != nil {
				http.Error(w, "Pay per game must be a dollar amount like 75 or 75.50", http.StatusBadRequest)
				return
			}
			payPresent = true
		}
		criteriaStr := r.FormValue("ranking_criteria")
		var criteria []string
		if criteriaStr != "" {
			for _, k := range strings.Split(criteriaStr, ",") {
				k = strings.TrimSpace(k)
				if _, ok := criteriaRegistry[k]; ok {
					criteria = append(criteria, k)
				}
			}
		}
		if len(criteria) == 0 {
			criteria = mydb.DefaultRankingCriteria
		}
		me.DB.UpdateDivision(did, name, criteria)
		me.DB.SetDivisionRules(did, r.FormValue("rules_html"))
		if n, err := strconv.Atoi(r.FormValue("umpires_needed")); err == nil {
			me.DB.SetDivisionUmpiresNeeded(did, n)
		}
		if n, err := strconv.Atoi(r.FormValue("game_minutes")); err == nil {
			me.DB.SetDivisionGameMinutes(did, n)
		}
		me.applyRoleNeeds(r, t, did)
		if payPresent {
			me.DB.SetDivisionPayPerGameCents(did, payCents)
		}
		http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions", t.ID), http.StatusSeeOther)
		return
	}
	me.render(w, "manageDivisionEdit", manageDivisionEditData{
		baseData:      newBaseWithTournament(r, t),
		Division:      division,
		AllCriteria:   AllCriteriaForUI(division.RankingCriteria),
		UmpiresNeeded: me.DB.DivisionUmpiresNeeded(did),
		PayPerGame:    payText(me.DB.DivisionPayPerGameCents(did)),
		RoleNeeds:     me.roleNeedRows(t, did),
	})
}

func (me *Env) ManageDivisionDelete(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	did, err := strconv.Atoi(ps.ByName("did"))
	if err != nil {
		http.Error(w, "Bad Division ID", http.StatusBadRequest)
		return
	}
	division := me.DB.ReturnDivisionByID(did)
	if division.ID == 0 || division.TournamentID != t.ID {
		http.Error(w, "Division not found", http.StatusNotFound)
		return
	}
	if me.hasRegistrations(t.ID, did) {
		me.renderError(w, r, http.StatusConflict, "Division not deleted", "Teams have registered for this division, so its records are kept. Close its registration instead.")
		return
	}
	if !me.DisableDelete {
		me.DB.DelDivision(did)
	}
	http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/divisions", t.ID), http.StatusSeeOther)
}

func (me *Env) ManageRules(w http.ResponseWriter, r *http.Request, ps httprouter.Params) {
	t, ok := me.tournamentFromRoute(w, r, ps)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		me.DB.SetTournamentRules(t.ID, r.FormValue("rules_html"))
		http.Redirect(w, r, fmt.Sprintf("/tournaments/%d/manage/rules", t.ID), http.StatusSeeOther)
		return
	}
	me.render(w, "manageRules", newBaseWithTournament(r, t))
}
