package mydb

import "time"

func (f *FakeDB) DivisionRegistration(divisionID int) RegSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.regSettings[divisionID]
	s.DivisionID = divisionID
	return s
}

func (f *FakeDB) SetDivisionRegistration(s RegSettings) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.regSettings == nil {
		f.regSettings = map[int]RegSettings{}
	}
	f.regSettings[s.DivisionID] = s
}

func (f *FakeDB) RegistrationText(tournamentID int) (info, waiver string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.regText[tournamentID]
	return t[0], t[1]
}

func (f *FakeDB) SetRegistrationText(tournamentID int, info, waiver string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.regText == nil {
		f.regText = map[int][2]string{}
	}
	f.regText[tournamentID] = [2]string{info, waiver}
}

func (f *FakeDB) AddRegistration(r Registration) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ID, r.CreatedAt, r.UserEmail = f.newID(), time.Now(), f.users[r.UserID].Email
	f.registrations = append(f.registrations, r)
	return r.ID, nil
}

func (f *FakeDB) Registrations(tournamentID int) []Registration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Registration
	for _, r := range f.registrations {
		if r.TournamentID == tournamentID {
			out = append(out, r)
		}
	}
	return out
}

func (f *FakeDB) ApproveRegistration(id int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.registrations {
		if r.ID != id || !r.Active() {
			continue
		}
		teamID := f.newID()
		f.teams[teamID] = Team{ID: teamID, TournamentID: r.TournamentID, Division: f.divisions[r.DivisionID], Name: r.TeamName, Coach: r.CoachName}
		f.registrations[i].Status, f.registrations[i].TeamID = RegApproved, teamID
		for _, role := range f.roles {
			if role.UserID == r.UserID && role.TournamentID == r.TournamentID {
				return teamID, nil
			}
		}
		f.roles = append(f.roles, TournamentRole{ID: f.newID(), UserID: r.UserID, TournamentID: r.TournamentID, Role: "coach", TeamID: teamID})
		return teamID, nil
	}
	return 0, ErrRegistrationDecided
}

func (f *FakeDB) CloseRegistration(id int, status string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.registrations {
		if r.ID == id && r.Active() {
			f.registrations[i].Status = status
			return true
		}
	}
	return false
}

func (f *FakeDB) SetRegistrationPaid(id int, paid bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.registrations {
		if f.registrations[i].ID == id {
			f.registrations[i].Paid = paid
		}
	}
}
