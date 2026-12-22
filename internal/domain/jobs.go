package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/audit"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
)

// StepView is one step of a job: what it needs and what is done.
type StepView struct {
	Step    string
	Need    float64 // good metres that the step must make
	In      float64 // metres that must go in for that
	Good    float64 // good metres made so far
	Waste   float64
	Running int
}

// Name is the step in words.
func (v StepView) Name() string { return StepName(v.Step) }

// Pct is the progress, at most 100.
func (v StepView) Pct() float64 { return min(100, ratio(v.Good, v.Need)*100) }

// Left is the length still to make.
func (v StepView) Left() float64 { return max(0, v.Need-v.Good) }

// FilmNeed is a ply of a job with the film it still needs.
type FilmNeed struct {
	Film   Film
	Step   string // where the film is used
	Metres float64
	Kg     float64
	Stock  float64 // free metres that are wide enough
}

// Short is the length that is missing in stock.
func (n FilmNeed) Short() float64 { return max(0, n.Metres-n.Stock) }

// JobView is a job with everything worked out from its runs and reels.
type JobView struct {
	Job
	Plies      []Film
	GSM        float64 // finished laminate
	Metres     float64 // good metres of the full web for the order
	StepViews  []StepView
	Needs      []FilmNeed
	FinishedKg float64 // finished reels, also delivered ones
	ReadyKg    float64 // finished reels that can be delivered
	SentKg     float64
	WasteKg    float64
	TrimKg     float64
	GapKg      float64
	ScrapKg    float64
	Runs       []RunView
	Reels      []ReelView
	Deliveries []DeliveryView
	History    []audit.Entry
}

// Yield is the finished weight as a share of everything that was worked up.
func (v JobView) Yield() float64 {
	return ratio(v.FinishedKg, v.FinishedKg+v.WasteKg+v.TrimKg+v.GapKg+v.ScrapKg) * 100
}

// DonePct is the finished weight as a share of the order.
func (v JobView) DonePct() float64 { return ratio(v.FinishedKg, v.OrderedKg) * 100 }

// MaxKg is the most that the customer accepts.
func (v JobView) MaxKg() float64 { return v.OrderedKg * (1 + v.OverPct/100) }

// index holds the records that most views need, loaded once for each request.
type index struct {
	films    map[int64]Film
	machines map[int64]Machine
	jobs     map[int64]Job
	reels    map[int64]Reel
	norms    map[string]Norm
}

func byID[T any, P store.Row[T]](tx *store.Tx, t *store.Table[T, P]) map[int64]T {
	out := map[int64]T{}
	for _, v := range t.List(tx, nil) {
		out[P(&v).GetMeta().ID] = v
	}
	return out
}

func (s *Service) index(tx *store.Tx) *index {
	x := &index{films: byID(tx, s.films), machines: byID(tx, s.machines), jobs: byID(tx, s.jobs), reels: byID(tx, s.reels), norms: map[string]Norm{}}
	for _, p := range Processes {
		x.norms[p] = s.norm(tx, p)
	}
	return x
}

// gsm is the weight of the web after a step.
func (x *index) gsm(j Job, step string) float64 {
	v := x.films[j.Films[0]].GSM()
	if j.Printed {
		v += j.Ink
	}
	if step == Print {
		return v
	}
	for i, id := range j.Films[1:] {
		if step == Lam1 && i == 1 {
			break
		}
		v += x.films[id].GSM() + j.Adhesive
	}
	return v
}

func (s *Service) jobView(tx *store.Tx, x *index, j Job) JobView {
	v := JobView{Job: j, GSM: x.gsm(j, Slit)}
	for _, id := range j.Films {
		v.Plies = append(v.Plies, x.films[id])
	}
	v.Metres = Length(j.OrderedKg, j.ReelWidth*float64(j.Lanes), v.GSM)
	steps := j.Steps()
	v.StepViews = make([]StepView, len(steps))
	need := v.Metres
	for i := len(steps) - 1; i >= 0; i-- {
		w := StepView{Step: steps[i], Need: need, In: x.norms[ProcessOf(steps[i])].Before(need)}
		need = w.In
		v.StepViews[i] = w
	}
	for _, r := range s.runs.List(tx, func(r Run) bool { return r.JobID == j.ID }) {
		for i := range v.StepViews {
			if w := &v.StepViews[i]; w.Step == r.Step {
				w.Good += r.Good()
				w.Waste += r.Wasted()
				if r.Running() {
					w.Running++
				}
			}
		}
		for _, w := range r.Wastes {
			v.WasteKg += w.Kg
		}
		for _, o := range r.Outs {
			v.TrimKg += o.TrimKg
		}
		v.GapKg += r.OpenKg
	}
	for _, r := range x.reels {
		if r.JobID != j.ID {
			continue
		}
		if r.Status == Scrapped {
			v.ScrapKg += r.Kg()
		} else if r.Step == Slit {
			v.FinishedKg += r.StartKg()
		}
		switch {
		case r.Step == Slit && r.Status == Free:
			v.ReadyKg += r.Kg()
		case r.Status == Delivered:
			v.SentKg += r.StartKg()
		}
	}
	return v
}

// needs works out which film the job still takes from stock.
func (v *JobView) needs(x *index) {
	for i, f := range v.Plies {
		n := FilmNeed{Film: f, Step: v.StepViews[0].Step}
		for _, w := range v.StepViews {
			if (i == 0 && w.Step == n.Step) || v.SecondFilm(w.Step) == f.ID && i > 0 && (i == 1) == (w.Step == Lam1) {
				n.Step = w.Step
				n.Metres = max(0, w.In-w.Good-w.Waste)
				if w.Good >= w.Need {
					n.Metres = 0
				}
			}
		}
		n.Kg = Weight(n.Metres, v.WebWidth, f.GSM())
		for _, r := range x.reels {
			if r.FilmID == f.ID && r.Status == Free && r.Width >= v.WebWidth {
				n.Stock += r.Metres
			}
		}
		v.Needs = append(v.Needs, n)
	}
}

// Jobs lists jobs by due date. State "" means open and on hold.
func (s *Service) Jobs(q, state string) (out []JobView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x := s.index(tx)
		for _, j := range s.jobs.List(tx, func(j Job) bool {
			ok := j.Status == state
			switch state {
			case "":
				ok = j.Status == Open || j.Status == OnHold
			case "late":
				ok = j.Late()
			case "all":
				ok = true
			}
			return ok && has(j.Number+" "+j.Customer+" "+j.Product, q)
		}) {
			out = append(out, s.jobView(tx, x, j))
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Due.Before(out[b].Due) })
	return out, err
}

func (s *Service) jobDetail(tx *store.Tx, j Job) JobView {
	x := s.index(tx)
	v := s.jobView(tx, x, j)
	v.needs(x)
	v.Runs = s.runViews(tx, x, func(r Run) bool { return r.JobID == j.ID })
	for _, r := range s.reels.List(tx, func(r Reel) bool { return r.JobID == j.ID }) {
		v.Reels = append(v.Reels, x.reel(r))
	}
	for _, d := range s.deliveries.List(tx, func(d Delivery) bool { return d.JobID == j.ID }) {
		v.Deliveries = append(v.Deliveries, x.delivery(d))
	}
	v.History = s.audit.For(tx, "job", j.ID)
	return v
}

// JobByID returns a job with its runs, reels and deliveries.
func (s *Service) JobByID(id int64) (v JobView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, id)
		if err == nil {
			v = s.jobDetail(tx, j)
		}
		return err
	})
	return v, err
}

// JobByNumber finds a job for the API.
func (s *Service) JobByNumber(number string) (v JobView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		j, ok := s.jobs.First(tx, func(j Job) bool { return j.Number == code(number) })
		if !ok {
			return store.ErrNotFound
		}
		v = s.jobDetail(tx, j)
		return nil
	})
	return v, err
}

// SaveJob adds a job (id 0) or changes one. The structure is fixed once a run
// exists, because the made reels carry its weight and material.
func (s *Service) SaveJob(actor string, id int64, in Job) (int64, error) {
	in.Number = code(in.Number)
	if in.Trim() < 0 {
		return id, fault.Invalid("reel_width", "%d lanes of %g mm need %g mm, the web has only %g mm.", in.Lanes, in.ReelWidth, float64(in.Lanes)*in.ReelWidth, in.WebWidth)
	}
	if len(in.Films) == 1 && in.CureHours > 0 {
		return id, fault.Invalid("cure_hours", "A job with one film is not laminated, so nothing has to cure.")
	}
	if len(in.Films) > 1 && in.Adhesive <= 0 {
		return id, fault.Invalid("adhesive", "Enter the dry weight of the adhesive.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if in.Number == "" {
			year := time.Now().Format("06")
			for n := s.jobs.Count(tx, nil) + 1; in.Number == "" || s.jobTaken(tx, in.Number, id); n++ {
				in.Number = fmt.Sprintf("J%s-%04d", year, n)
			}
		}
		if s.jobTaken(tx, in.Number, id) {
			return fault.Invalid("number", "The number %s is already used.", in.Number)
		}
		action := "created"
		if id != 0 {
			old, err := s.jobs.Get(tx, id)
			if err != nil {
				return err
			}
			if old.Status == Closed || old.Status == Cancelled {
				return fault.Invalid("", "The job is %s.", old.Status)
			}
			same := old.Printed == in.Printed && old.Ink == in.Ink && old.Adhesive == in.Adhesive && old.WebWidth == in.WebWidth &&
				old.Lanes == in.Lanes && old.ReelWidth == in.ReelWidth && fmt.Sprint(old.Films) == fmt.Sprint(in.Films)
			if !same && s.runs.Count(tx, func(r Run) bool { return r.JobID == id }) > 0 {
				return fault.Invalid("", "Work has started, so films, printing, weights, widths and lanes are fixed.")
			}
			in.Meta, in.Status, in.EndedAt, action = old.Meta, old.Status, old.EndedAt, "updated"
		} else {
			in.Status = Open
			if in.Due.Before(Today()) {
				return fault.Invalid("due", "The due date is in the past.")
			}
		}
		for _, f := range in.Films {
			if _, err := s.films.Get(tx, f); err != nil {
				return fault.Invalid("film1", "Choose the films from the list.")
			}
		}
		if err := put(tx, s.jobs, &in); err != nil {
			return err
		}
		id = in.ID
		return s.note(tx, actor, action, "job", id, "%s, %g kg, due %s, curing %g h", in.Product, in.OrderedKg, in.Due.Local().Format("2 Jan 2006"), in.CureHours)
	})
	return id, err
}

func (s *Service) jobTaken(tx *store.Tx, number string, id int64) bool {
	_, dup := s.jobs.First(tx, func(j Job) bool { return j.Number == number && j.ID != id })
	return dup
}

// SetJobStatus holds, reopens, closes or cancels a job.
func (s *Service) SetJobStatus(actor string, id int64, status, why string) error {
	return s.db.Update(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, id)
		if err != nil {
			return err
		}
		if j.Status == status {
			return fault.Invalid("", "The job is already in this state.")
		}
		if why == "" && status != Open {
			return fault.Invalid("reason", "Write down why.")
		}
		if status != Open {
			if r, ok := s.runs.First(tx, func(r Run) bool { return r.JobID == id && r.Running() }); ok {
				return fault.Invalid("", "Finish the run of %s first.", StepName(r.Step))
			}
		}
		if status == Cancelled && s.deliveries.Count(tx, func(d Delivery) bool { return d.JobID == id }) > 0 {
			return fault.Invalid("", "Reels of this job were delivered. Close it instead.")
		}
		j.Status, j.EndedAt = status, time.Time{}
		if status == Closed || status == Cancelled {
			j.EndedAt = time.Now().UTC()
		}
		if err := s.jobs.Update(tx, &j); err != nil {
			return err
		}
		return s.note(tx, actor, "status "+status, "job", id, "%s", why)
	})
}

// DeliveryView is a delivery with its job and reels.
type DeliveryView struct {
	Delivery
	Job  Job
	List []ReelView
}

func (x *index) delivery(d Delivery) DeliveryView {
	v := DeliveryView{Delivery: d, Job: x.jobs[d.JobID]}
	for _, id := range d.Reels {
		v.List = append(v.List, x.reel(x.reels[id]))
	}
	return v
}

// Deliver sends finished reels to the customer. more allows a weight above the
// accepted over-delivery.
func (s *Service) Deliver(actor string, jobID int64, reels []int64, ref string, more bool) (id int64, err error) {
	if len(reels) == 0 {
		return 0, fault.Invalid("", "Tick the reels that leave.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		x := s.index(tx)
		j, err := s.jobs.Get(tx, jobID)
		if err != nil {
			return err
		}
		if j.Status != Open {
			return fault.Invalid("", "The job is not open.")
		}
		v := s.jobView(tx, x, j)
		d := Delivery{JobID: jobID, Ref: ref, By: actor}
		seen := map[int64]bool{}
		for _, id := range reels {
			r, ok := x.reels[id]
			if !ok || r.JobID != jobID || r.Step != Slit || seen[id] {
				return fault.Invalid("", "Choose finished reels of this job.")
			}
			if r.Status != Free {
				return fault.Invalid("", "Reel %s cannot leave: %s.", r.Number, r.StatusText())
			}
			seen[id] = true
			d.Reels, d.Kg = append(d.Reels, id), d.Kg+r.Kg()
			r.Status, r.EndedAt = Delivered, time.Now().UTC()
			if err := s.reels.Update(tx, &r); err != nil {
				return err
			}
		}
		if total := v.SentKg + d.Kg; total > v.MaxKg()+0.0001 && !more {
			return fault.Invalid("", "Together %.1f kg would be delivered, the customer accepts %.1f kg.", total, v.MaxKg())
		}
		if err := s.deliveries.Insert(tx, &d); err != nil {
			return err
		}
		id = d.ID
		return s.note(tx, actor, "delivered", "job", jobID, "%d reels, %.1f kg, %s", len(d.Reels), d.Kg, ref)
	})
	return id, err
}

// Deliveries lists deliveries, newest first.
func (s *Service) Deliveries(q string) (out []DeliveryView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x := s.index(tx)
		list := s.deliveries.List(tx, nil)
		for i := len(list) - 1; i >= 0; i-- {
			if j := x.jobs[list[i].JobID]; has(j.Number+" "+j.Customer+" "+j.Product+" "+list[i].Ref, q) {
				out = append(out, x.delivery(list[i]))
			}
		}
		return nil
	})
	return out, err
}

// DeliveryByID returns one delivery.
func (s *Service) DeliveryByID(id int64) (v DeliveryView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		d, err := s.deliveries.Get(tx, id)
		if err == nil {
			v = s.index(tx).delivery(d)
		}
		return err
	})
	return v, err
}
