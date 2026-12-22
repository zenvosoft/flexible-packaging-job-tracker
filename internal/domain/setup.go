package domain

import (
	"sort"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
)

// FilmView is a film with its stock.
type FilmView struct {
	Film
	Reels  int
	Metres float64
	Kg     float64
}

// Films lists the films with their free stock.
func (s *Service) Films(q string, activeOnly bool) (out []FilmView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		at := map[int64]int{}
		for _, f := range s.films.List(tx, func(f Film) bool { return (f.Active || !activeOnly) && has(f.Code+" "+f.Name, q) }) {
			at[f.ID] = len(out)
			out = append(out, FilmView{Film: f})
		}
		for _, r := range s.reels.List(tx, func(r Reel) bool { return r.Status == Free && r.FilmID != 0 }) {
			if i, ok := at[r.FilmID]; ok {
				out[i].Reels++
				out[i].Metres += r.Metres
				out[i].Kg += r.Kg()
			}
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// FilmByID returns one film.
func (s *Service) FilmByID(id int64) (f Film, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		f, err = s.films.Get(tx, id)
		return err
	})
	return f, err
}

// SaveFilm adds a film (id 0) or changes one.
func (s *Service) SaveFilm(actor string, id int64, in Film) (int64, error) {
	in.Code = code(in.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.films.First(tx, func(f Film) bool { return f.Code == in.Code && f.ID != id }); dup {
			return fault.Invalid("code", "The code %s is already used.", in.Code)
		}
		if id != 0 {
			old, err := s.films.Get(tx, id)
			if err != nil {
				return err
			}
			if old.GSM() != in.GSM() && s.reels.Count(tx, func(r Reel) bool { return r.FilmID == id }) > 0 {
				return fault.Invalid("thickness", "Reels of this film exist, so thickness and density are fixed. Add a new film instead.")
			}
			in.Meta = old.Meta
		}
		if err := put(tx, s.films, &in); err != nil {
			return err
		}
		id = in.ID
		return s.note(tx, actor, "saved", "film", id, "%s %s, %g micrometres, %g g/cm3, active %t", in.Code, in.Name, in.Thickness, in.Density, in.Active)
	})
	return id, err
}

// Machines lists machines by process and name.
func (s *Service) Machines(activeOnly bool) (out []Machine, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.machines.List(tx, func(m Machine) bool { return m.Active || !activeOnly })
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, err
}

// MachineByID returns one machine.
func (s *Service) MachineByID(id int64) (m Machine, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		m, err = s.machines.Get(tx, id)
		return err
	})
	return m, err
}

// SaveMachine adds a machine (id 0) or changes one.
func (s *Service) SaveMachine(actor string, id int64, in Machine) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.machines.First(tx, func(m Machine) bool { return code(m.Name) == code(in.Name) && m.ID != id }); dup {
			return fault.Invalid("name", "This machine already exists.")
		}
		if id != 0 {
			old, err := s.machines.Get(tx, id)
			if err != nil {
				return err
			}
			if old.Process != in.Process && s.runs.Count(tx, func(r Run) bool { return r.MachineID == id }) > 0 {
				return fault.Invalid("process", "The machine has runs, so its process is fixed.")
			}
			if !in.Active && s.runs.Count(tx, func(r Run) bool { return r.MachineID == id && r.Running() }) > 0 {
				return fault.Invalid("active", "The machine is running.")
			}
			in.Meta = old.Meta
		}
		if err := put(tx, s.machines, &in); err != nil {
			return err
		}
		id = in.ID
		return s.note(tx, actor, "saved", "machine", id, "%s, %s, active %t", in.Name, in.ProcessText(), in.Active)
	})
	return id, err
}

// Norms lists the allowances of all processes.
func (s *Service) Norms() (out []Norm, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, p := range Processes {
			out = append(out, s.norm(tx, p))
		}
		return nil
	})
	return out, err
}

// SaveNorm changes the allowance of a process.
func (s *Service) SaveNorm(actor string, in Norm) error {
	return s.db.Update(func(tx *store.Tx) error {
		in.Meta = s.norm(tx, in.Process).Meta
		if err := put(tx, s.norms, &in); err != nil {
			return err
		}
		return s.note(tx, actor, "saved", "norm", in.ID, "%s: set-up %g m, waste %g %%, tolerance %g %%", in.ProcessText(), in.Setup, in.Waste, in.Tolerance)
	})
}

// Dashboard is the state of the plant now.
type Dashboard struct {
	Open, Late   int
	Running      []RunView
	Curing, Held []ReelView
	Jobs         []JobView
	ReadyKg      float64
}

// DashboardData collects the start page.
func (s *Service) DashboardData() (d Dashboard, err error) {
	if d.Jobs, err = s.Jobs("", ""); err != nil {
		return d, err
	}
	for _, j := range d.Jobs {
		d.ReadyKg += j.ReadyKg
		if j.Status == Open {
			d.Open++
		}
		if j.Late() {
			d.Late++
		}
	}
	d.Jobs = d.Jobs[:min(10, len(d.Jobs))]
	if d.Running, err = s.Runs("", "", time.Time{}, time.Time{}); err != nil {
		return d, err
	}
	if d.Held, err = s.Reels(ReelFilter{State: Held}); err != nil {
		return d, err
	}
	d.Curing, err = s.Reels(ReelFilter{State: "curing"})
	return d, err
}

// ProcessSum is the output of a kind of machine, or of one machine.
type ProcessSum struct {
	Name                      string
	Runs                      int
	Good, Waste, Gap, Minutes float64 // metres and minutes
	WasteKg                   float64
}

// WastePct is the recorded waste as a share of all web that ran.
func (p ProcessSum) WastePct() float64 { return ratio(p.Waste, p.Good+p.Waste) * 100 }

// Speed is the good length per minute, stops included.
func (p ProcessSum) Speed() float64 { return perMinute(p.Good, p.Minutes) }

// ReasonSum is the waste of one reason.
type ReasonSum struct {
	Reason string
	Metres float64
	Kg     float64
}

// Report covers the runs that finished in a period and the jobs they belong to.
type Report struct {
	Machines []ProcessSum
	Reasons  []ReasonSum
	Jobs     []JobView
	WasteKg  float64
	TrimKg   float64
	ScrapKg  float64
	SentKg   float64
}

// ReportFor builds the report of a period.
func (s *Service) ReportFor(from, end time.Time) (rep Report, err error) {
	in := func(t time.Time) bool { return !t.Before(from) && t.Before(end) }
	err = s.db.View(func(tx *store.Tx) error {
		x := s.index(tx)
		sums, reasons, jobs := map[int64]*ProcessSum{}, map[string]*ReasonSum{}, map[int64]bool{}
		for _, r := range s.runs.List(tx, func(r Run) bool { return !r.Running() && in(r.EndedAt) }) {
			m := x.machines[r.MachineID]
			p := sums[m.ID]
			if p == nil {
				p = &ProcessSum{Name: m.Name + ", " + m.ProcessText()}
				sums[m.ID] = p
			}
			p.Runs++
			p.Good += r.Good()
			p.Waste += r.Wasted()
			p.Gap += r.Gap()
			p.Minutes += r.EndedAt.Sub(r.CreatedAt).Minutes()
			jobs[r.JobID] = true
			for _, w := range r.Wastes {
				q := reasons[w.Reason]
				if q == nil {
					q = &ReasonSum{Reason: w.Reason}
					reasons[w.Reason] = q
				}
				q.Metres += w.Metres
				q.Kg += w.Kg
				p.WasteKg += w.Kg
				rep.WasteKg += w.Kg
			}
			for _, o := range r.Outs {
				rep.TrimKg += o.TrimKg
			}
		}
		for _, r := range x.reels {
			if r.Status == Scrapped && in(r.EndedAt) {
				rep.ScrapKg += r.Kg()
			}
		}
		for _, d := range s.deliveries.List(tx, func(d Delivery) bool { return in(d.CreatedAt) }) {
			rep.SentKg += d.Kg
		}
		for _, p := range sums {
			rep.Machines = append(rep.Machines, *p)
		}
		for _, q := range reasons {
			rep.Reasons = append(rep.Reasons, *q)
		}
		for _, j := range s.jobs.List(tx, func(j Job) bool { return jobs[j.ID] }) {
			rep.Jobs = append(rep.Jobs, s.jobView(tx, x, j))
		}
		return nil
	})
	sort.Slice(rep.Machines, func(a, b int) bool { return rep.Machines[a].Name < rep.Machines[b].Name })
	sort.Slice(rep.Reasons, func(a, b int) bool {
		if rep.Reasons[a].Kg != rep.Reasons[b].Kg {
			return rep.Reasons[a].Kg > rep.Reasons[b].Kg
		}
		return rep.Reasons[a].Reason < rep.Reasons[b].Reason
	})
	return rep, err
}
