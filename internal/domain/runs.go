package domain

import (
	"fmt"
	"slices"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/audit"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
)

// LoadView is a load with its reel.
type LoadView struct {
	Load
	Reel ReelView
}

// OutView is an output with its reels. No counts from 1.
type OutView struct {
	Out
	No   int
	List []ReelView
}

// RunView is a run with the names a page needs.
type RunView struct {
	Run
	Job     Job
	Machine Machine
	LoadsV  []LoadView
	OutsV   []OutView
	Limit   float64 // unexplained metres that are allowed
	History []audit.Entry
}

// StepText is the step in words.
func (v RunView) StepText() string { return StepName(v.Step) }

// Second reports whether the run laminates a second film to the web.
func (v RunView) Second() bool { return v.Job.SecondFilm(v.Step) != 0 }

// On is the reel on an unwind, or nil.
func (v RunView) On(unwind int64) *LoadView {
	for i := range v.LoadsV {
		if l := &v.LoadsV[i]; l.Unwind == unwind && !l.Off {
			return l
		}
	}
	return nil
}

// BadGap reports whether too much length is unexplained at the end.
func (v RunView) BadGap() bool { return !v.Running() && (v.Gap() > v.Limit || -v.Gap() > v.Limit) }

func (s *Service) runViews(tx *store.Tx, x *index, keep func(Run) bool) []RunView {
	list := s.runs.List(tx, keep)
	out := make([]RunView, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		r := list[i]
		v := RunView{Run: r, Job: x.jobs[r.JobID], Machine: x.machines[r.MachineID], Limit: r.Taken(1) * x.norms[ProcessOf(r.Step)].Tolerance / 100}
		for _, l := range r.Loads {
			v.LoadsV = append(v.LoadsV, LoadView{Load: l, Reel: x.reel(x.reels[l.ReelID])})
		}
		for n, o := range r.Outs {
			w := OutView{Out: o, No: n + 1}
			for _, id := range o.Reels {
				w.List = append(w.List, x.reel(x.reels[id]))
			}
			v.OutsV = append(v.OutsV, w)
		}
		out = append(out, v)
	}
	return out
}

// Runs lists runs, newest first. State "" means running, "all" also finished.
func (s *Service) Runs(q, state string, from, end time.Time) (out []RunView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, v := range s.runViews(tx, s.index(tx), func(r Run) bool {
			return (state == "all" || r.Running()) && (from.IsZero() || !r.CreatedAt.Before(from)) && (end.IsZero() || r.CreatedAt.Before(end))
		}) {
			if has(v.Job.Number+" "+v.Job.Product+" "+v.Machine.Name+" "+v.Operator+" "+v.StepText(), q) {
				out = append(out, v)
			}
		}
		return nil
	})
	return out, err
}

// RunByID returns one run.
func (s *Service) RunByID(id int64) (v RunView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		list := s.runViews(tx, s.index(tx), func(r Run) bool { return r.ID == id })
		if len(list) == 0 {
			return store.ErrNotFound
		}
		v = list[0]
		v.History = s.audit.For(tx, "run", id)
		return nil
	})
	return v, err
}

// StartRun begins a step of a job on a machine.
func (s *Service) StartRun(actor string, jobID int64, step string, machineID int64) (id int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		j, err := s.jobs.Get(tx, jobID)
		if err != nil {
			return err
		}
		if j.Status != Open {
			return fault.Invalid("", "The job is %s.", j.StatusText())
		}
		if !slices.Contains(j.Steps(), step) {
			return fault.Invalid("step", "This job has no such step.")
		}
		m, err := s.machines.Get(tx, machineID)
		if err != nil || !m.Active || m.Process != ProcessOf(step) {
			return fault.Invalid("machine_id", "Choose a machine for %s.", StepName(step))
		}
		if r, busy := s.runs.First(tx, func(r Run) bool { return r.MachineID == machineID && r.Running() }); busy {
			other, _ := s.jobs.Get(tx, r.JobID)
			return fault.Invalid("machine_id", "%s still runs %s. Finish that run first.", m.Name, other.Number)
		}
		r := Run{JobID: jobID, Step: step, MachineID: machineID, Operator: actor}
		if err := s.runs.Insert(tx, &r); err != nil {
			return err
		}
		id = r.ID
		if err := s.note(tx, actor, "started", "run", id, "%s of %s on %s", StepName(step), j.Number, m.Name); err != nil {
			return err
		}
		return s.note(tx, actor, "run started", "job", jobID, "%s on %s", StepName(step), m.Name)
	})
	return id, err
}

// onRun loads a running run, lets fn alter it, saves it and writes the history.
func (s *Service) onRun(actor string, id int64, action string, fn func(tx *store.Tx, r *Run, j Job) (string, error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.runs.Get(tx, id)
		if err != nil {
			return err
		}
		if !r.Running() {
			return fault.Invalid("", "This run is finished.")
		}
		// The lists are shared with the stored record. Without a copy, a refused
		// change would stay in memory.
		r.Loads, r.Outs, r.Wastes = slices.Clone(r.Loads), slices.Clone(r.Outs), slices.Clone(r.Wastes)
		j, err := s.jobs.Get(tx, r.JobID)
		if err != nil {
			return err
		}
		text, err := fn(tx, &r, j)
		if err != nil || text == "" { // "" = nothing to save
			return err
		}
		if err := s.runs.Update(tx, &r); err != nil {
			return err
		}
		return s.note(tx, actor, action, "run", id, "%s", text)
	})
}

// takeOff ends a load. The rest goes back to stock, an empty reel is used up.
func (s *Service) takeOff(tx *store.Tx, l *Load, rest float64) error {
	if rest < 0 || rest > l.Metres {
		return fault.Invalid("", "The rest must be between 0 and %.0f metres.", l.Metres)
	}
	r, err := s.reels.Get(tx, l.ReelID)
	if err != nil {
		return err
	}
	l.Off, l.Rest = true, rest
	r.Metres, r.Status = rest, Free
	if rest == 0 {
		r.Status, r.EndedAt = Used, time.Now().UTC()
	}
	return s.reels.Update(tx, &r)
}

// LoadReel puts a reel on an unwind. A reel that is still there counts as
// empty, because that is the normal case at a splice.
func (s *Service) LoadReel(actor string, runID int64, number string, unwind int64) error {
	return s.onRun(actor, runID, "loaded", func(tx *store.Tx, run *Run, j Job) (string, error) {
		r, ok := s.reelNumber(tx, number)
		if !ok {
			return "", fault.Invalid("number", "There is no reel with the number %s.", code(number))
		}
		v := s.index(tx).reel(r)
		before, film := j.Before(run.Step), j.Films[0]
		if unwind == 2 {
			before, film = "", j.SecondFilm(run.Step)
			if film == 0 {
				return "", fault.Invalid("", "Only a lamination has a second unwind.")
			}
		}
		switch {
		case before == "" && r.FilmID != film:
			want, err := s.films.Get(tx, film)
			if err != nil {
				return "", err
			}
			return "", fault.Invalid("number", "Wrong reel: %s is %s. This unwind needs film %s, %s.", r.Number, v.Title(), want.Code, want.Name)
		case before != "" && (r.JobID != j.ID || r.Step != before):
			return "", fault.Invalid("number", "Wrong reel: %s is not a reel from %s of %s.", r.Number, StepName(before), j.Number)
		case r.Status != Free:
			return "", fault.Invalid("number", "Reel %s cannot be used: %s.", r.Number, r.StatusText())
		case r.Width < j.WebWidth:
			return "", fault.Invalid("number", "Reel %s is %g mm wide, the job needs %g mm.", r.Number, r.Width, j.WebWidth)
		case run.Step == Slit && v.Curing():
			return "", fault.Invalid("number", "Reel %s is still curing until %s.", r.Number, v.ReadyAt().Local().Format("2 Jan 15:04"))
		}
		for i := range run.Loads {
			if l := &run.Loads[i]; l.Unwind == unwind && !l.Off {
				if err := s.takeOff(tx, l, 0); err != nil {
					return "", err
				}
			}
		}
		run.Loads = append(run.Loads, Load{ReelID: r.ID, Unwind: unwind, Metres: r.Metres})
		r.Status = Mounted
		return fmt.Sprintf("%s, %.0f m, on unwind %d", r.Number, r.Metres, unwind), s.reels.Update(tx, &r)
	})
}

// UnloadReel takes a reel off before it is empty.
func (s *Service) UnloadReel(actor string, runID, unwind int64, rest float64) error {
	return s.onRun(actor, runID, "taken off", func(tx *store.Tx, run *Run, _ Job) (string, error) {
		for i := range run.Loads {
			if l := &run.Loads[i]; l.Unwind == unwind && !l.Off {
				r, err := s.reels.Get(tx, l.ReelID)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("%s with %.0f m left", r.Number, rest), s.takeOff(tx, l, rest)
			}
		}
		return "", fault.Invalid("", "There is no reel on this unwind.")
	})
}

// base is the reel that gives the web its width: the last one on unwind 1.
func (s *Service) base(tx *store.Tx, run *Run) (Reel, error) {
	for i := len(run.Loads) - 1; i >= 0; i-- {
		if run.Loads[i].Unwind == 1 {
			return s.reels.Get(tx, run.Loads[i].ReelID)
		}
	}
	return Reel{}, fault.Invalid("", "Load a reel first.")
}

// room checks that a new length can come from the reels that were loaded.
func room(run *Run, more float64) error {
	loaded := 0.0
	for _, l := range run.Loads {
		if l.Unwind == 1 {
			loaded += l.Metres - l.Rest
		}
	}
	// Counters and labels differ a little, so 2 % more than the labels say is accepted.
	if total := run.Good() + run.Wasted() + more; total > loaded*1.02 {
		return fault.Invalid("metres", "Together %.0f m were counted, but the loaded reels hold only %.0f m. Load the next reel first.", total, loaded)
	}
	return nil
}

// Output records a finished reel, or a cut with one reel for each lane. A
// repeated ref changes nothing and returns again = true.
func (s *Service) Output(actor string, runID int64, metres float64, splices int64, ref string) (numbers []string, again bool, err error) {
	if metres < 1 {
		return nil, false, fault.Invalid("metres", "Enter the good metres.")
	}
	err = s.onRun(actor, runID, "made", func(tx *store.Tx, run *Run, j Job) (string, error) {
		if ref != "" && slices.ContainsFunc(run.Outs, func(o Out) bool { return o.Ref == ref }) {
			again = true
			return "", nil
		}
		base, err := s.base(tx, run)
		if err != nil {
			return "", err
		}
		out := Out{Metres: metres, Splices: splices, At: time.Now().UTC(), By: actor, Ref: ref}
		var parents []int64
		second := false
		for i := range run.Loads {
			if l := &run.Loads[i]; !l.Counted {
				if !slices.Contains(parents, l.ReelID) {
					parents = append(parents, l.ReelID)
				}
				second = second || l.Unwind == 2
				l.Counted = l.Off
			}
		}
		if j.SecondFilm(run.Step) != 0 && !second {
			return "", fault.Invalid("", "Load the film on unwind 2 first.")
		}
		if !slices.ContainsFunc(run.Loads, func(l Load) bool { return l.Unwind == 1 && slices.Contains(parents, l.ReelID) }) {
			return "", fault.Invalid("", "Load the next reel first.")
		}
		if err := room(run, metres); err != nil {
			return "", err
		}
		x := s.index(tx)
		gsm := x.gsm(j, run.Step)
		lanes, width := int64(1), base.Width
		if run.Step == Slit {
			lanes, width = j.Lanes, j.ReelWidth
			out.TrimKg = Weight(metres, base.Width-float64(lanes)*width, gsm)
		}
		for lane := int64(1); lane <= lanes; lane++ {
			r := Reel{
				Number: s.nextNumber(tx, run.Step), JobID: j.ID, RunID: run.ID, Step: run.Step, Parents: parents,
				Width: width, GSM: gsm, Start: metres, Metres: metres, Splices: splices, Status: Free,
			}
			if run.Step == Slit {
				r.Lane = lane
			}
			if err := s.reels.Insert(tx, &r); err != nil {
				return "", err
			}
			if err := s.note(tx, actor, "made", "reel", r.ID, "%s of %s, %.0f m, %d splices", StepName(run.Step), j.Number, metres, splices); err != nil {
				return "", err
			}
			out.Reels = append(out.Reels, r.ID)
			numbers = append(numbers, r.Number)
		}
		run.Outs = append(run.Outs, out)
		return fmt.Sprintf("%s, %.0f m, %d splices", span(numbers), metres, splices), nil
	})
	return numbers, again, err
}

// perMinute is a speed, or 0 when the time is too short to say anything.
func perMinute(metres, minutes float64) float64 {
	if minutes < 1 {
		return 0
	}
	return metres / minutes
}

// span shortens a list of numbers to "first to last".
func span(numbers []string) string {
	if len(numbers) == 1 {
		return numbers[0]
	}
	return numbers[0] + " to " + numbers[len(numbers)-1]
}

// Correct changes the length of an output while the run is open and none of
// its reels was used. no counts from 1.
func (s *Service) Correct(actor string, runID int64, no int, metres float64) error {
	return s.onRun(actor, runID, "corrected", func(tx *store.Tx, run *Run, _ Job) (string, error) {
		if no < 1 || no > len(run.Outs) || metres < 1 {
			return "", fault.Invalid("", "Choose an output and enter its metres.")
		}
		o := &run.Outs[no-1]
		if err := room(run, metres-o.Metres); err != nil {
			return "", err
		}
		for _, id := range o.Reels {
			r, err := s.reels.Get(tx, id)
			if err != nil {
				return "", err
			}
			if r.Status != Free && r.Status != Held || r.Metres != r.Start {
				return "", fault.Invalid("", "Reel %s was already used.", r.Number)
			}
			r.Start, r.Metres = metres, metres
			if err := s.reels.Update(tx, &r); err != nil {
				return "", err
			}
		}
		text := fmt.Sprintf("output %d from %.0f to %.0f m", no, o.Metres, metres)
		o.TrimKg *= metres / o.Metres
		o.Metres = metres
		return text, nil
	})
}

// AddWaste records a length that was taken out. A repeated ref changes nothing.
func (s *Service) AddWaste(actor string, runID int64, metres float64, reason, ref string) (again bool, err error) {
	if metres <= 0 {
		return false, fault.Invalid("metres", "Enter the metres of waste.")
	}
	if !slices.Contains(WasteReasons, reason) {
		return false, fault.Invalid("reason", "Choose a reason from the list.")
	}
	err = s.onRun(actor, runID, "waste", func(tx *store.Tx, run *Run, j Job) (string, error) {
		if ref != "" && slices.ContainsFunc(run.Wastes, func(w Waste) bool { return w.Ref == ref }) {
			again = true
			return "", nil
		}
		base, err := s.base(tx, run)
		if err != nil {
			return "", err
		}
		if err := room(run, metres); err != nil {
			return "", err
		}
		kg := Weight(metres, base.Width, s.index(tx).gsm(j, run.Step))
		run.Wastes = append(run.Wastes, Waste{Metres: metres, Kg: kg, Reason: reason, At: time.Now().UTC(), By: actor, Ref: ref})
		return fmt.Sprintf("%.0f m, %s", metres, reason), nil
	})
	return again, err
}

// Finish ends a run. rest holds what is left on unwind 1 and 2. A length that
// is neither good nor waste needs a note when it is above the tolerance.
func (s *Service) Finish(actor string, runID int64, rest [2]float64, note string) error {
	return s.onRun(actor, runID, "finished", func(tx *store.Tx, run *Run, j Job) (string, error) {
		for i := range run.Loads {
			if l := &run.Loads[i]; !l.Off {
				if err := s.takeOff(tx, l, rest[l.Unwind-1]); err != nil {
					return "", err
				}
			}
		}
		gap, limit := run.Gap(), run.Taken(1)*s.norm(tx, ProcessOf(run.Step)).Tolerance/100
		if (gap > limit || -gap > limit) && note == "" {
			return "", fault.Invalid("note", "%.0f m were used, but %.0f m good and %.0f m waste were counted. Correct the rest or the counts, or write down why.",
				run.Taken(1), run.Good(), run.Wasted())
		}
		if base, err := s.base(tx, run); err == nil {
			run.OpenKg = max(0, Weight(gap, base.Width, s.index(tx).gsm(j, run.Step)))
		}
		run.EndedAt, run.Note = time.Now().UTC(), note
		text := fmt.Sprintf("%.0f m good, %.0f m waste, %.0f m unexplained", run.Good(), run.Wasted(), gap)
		return text, s.note(tx, actor, "run finished", "job", j.ID, "%s: %s", StepName(run.Step), text)
	})
}
