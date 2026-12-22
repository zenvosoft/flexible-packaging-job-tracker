package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/audit"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
)

// ReelView is a reel with the names a list needs.
type ReelView struct {
	Reel
	Film Film
	Job  Job
}

// ReadyAt is when a laminated reel may be slit, or zero when nothing cures.
// It follows the curing time of the job, so a planner can correct that.
func (v ReelView) ReadyAt() time.Time {
	steps := v.Job.Steps()
	if v.Job.CureHours == 0 || len(steps) < 2 || v.Step != steps[len(steps)-2] {
		return time.Time{}
	}
	return v.CreatedAt.Add(time.Duration(v.Job.CureHours * float64(time.Hour)))
}

// Curing reports whether the adhesive needs more time.
func (v ReelView) Curing() bool { return time.Now().Before(v.ReadyAt()) }

// Title says what the reel is in one line.
func (v ReelView) Title() string {
	if v.FilmID != 0 {
		return v.Film.Name
	}
	return v.Job.Product
}

func (x *index) reel(r Reel) ReelView {
	return ReelView{Reel: r, Film: x.films[r.FilmID], Job: x.jobs[r.JobID]}
}

// ReelFilter narrows the reel list. State "" means everything in the plant.
type ReelFilter struct {
	Q, Kind, State string
}

func (f ReelFilter) match(v ReelView) bool {
	switch f.Kind {
	case "":
	case "film":
		if v.Step != "" {
			return false
		}
	case "lam":
		if v.Step != Lam1 && v.Step != Lam2 {
			return false
		}
	default:
		if v.Step != f.Kind {
			return false
		}
	}
	switch f.State {
	case "":
		if v.Status == Used || v.Status == Delivered || v.Status == Scrapped {
			return false
		}
	case "all":
	case "curing":
		if v.Status != Free || !v.Curing() {
			return false
		}
	default:
		if v.Status != f.State {
			return false
		}
	}
	return has(v.Number+" "+v.Lot+" "+v.Supplier+" "+v.Film.Code+" "+v.Film.Name+" "+v.Job.Number+" "+v.Job.Product+" "+v.Job.Customer+" "+v.Place, f.Q)
}

// Reels lists reels, newest first.
func (s *Service) Reels(f ReelFilter) (out []ReelView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x := s.index(tx)
		list := s.reels.List(tx, nil)
		for i := len(list) - 1; i >= 0; i-- {
			if v := x.reel(list[i]); f.match(v) {
				out = append(out, v)
			}
		}
		return nil
	})
	return out, err
}

// ReelDetail is a reel with where it came from and where it went.
type ReelDetail struct {
	ReelView
	From       []ReelView // all reels it was made of, back to the film
	Into       []ReelView // all reels made of it, up to the finished ones
	Deliveries []DeliveryView
	Run        *RunView // the run that made it
	Mounted    *RunView // the run that uses it now
	History    []audit.Entry
}

// back collects the ancestors of a reel, forward the descendants.
func (x *index) back(id int64) []int64 {
	var out []int64
	seen := map[int64]bool{id: true}
	for queue := x.reels[id].Parents; len(queue) > 0; {
		n := queue[0]
		queue = queue[1:]
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
			queue = append(queue[:len(queue):len(queue)], x.reels[n].Parents...)
		}
	}
	return out
}

func (x *index) forward(id int64) []int64 {
	children := map[int64][]int64{}
	for _, r := range x.reels {
		for _, p := range r.Parents {
			children[p] = append(children[p], r.ID)
		}
	}
	var out []int64
	seen := map[int64]bool{id: true}
	for queue := children[id]; len(queue) > 0; {
		n := queue[0]
		queue = queue[1:]
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
			queue = append(queue[:len(queue):len(queue)], children[n]...)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

func (s *Service) reelDetail(tx *store.Tx, id int64) (v ReelDetail, err error) {
	r, err := s.reels.Get(tx, id)
	if err != nil {
		return v, err
	}
	x := s.index(tx)
	v.ReelView = x.reel(r)
	for _, n := range x.back(id) {
		v.From = append(v.From, x.reel(x.reels[n]))
	}
	reach := map[int64]bool{id: true}
	for _, n := range x.forward(id) {
		reach[n] = true
		v.Into = append(v.Into, x.reel(x.reels[n]))
	}
	for _, d := range s.deliveries.List(tx, nil) {
		for _, n := range d.Reels {
			if reach[n] {
				v.Deliveries = append(v.Deliveries, x.delivery(d))
				break
			}
		}
	}
	if runs := s.runViews(tx, x, func(q Run) bool { return q.ID == r.RunID }); len(runs) > 0 {
		v.Run = &runs[0]
	}
	if r.Status == Mounted {
		for _, q := range s.runViews(tx, x, Run.Running) {
			for _, l := range q.Loads {
				if l.ReelID == id && !l.Off {
					v.Mounted = &q
				}
			}
		}
	}
	v.History = s.audit.For(tx, "reel", id)
	return v, nil
}

// ReelByID returns a reel with its trace.
func (s *Service) ReelByID(id int64) (v ReelDetail, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		v, err = s.reelDetail(tx, id)
		return err
	})
	return v, err
}

// ReelByNumber returns a reel with its trace for the API.
func (s *Service) ReelByNumber(number string) (v ReelDetail, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		r, ok := s.reelNumber(tx, number)
		if !ok {
			return store.ErrNotFound
		}
		v, err = s.reelDetail(tx, r.ID)
		return err
	})
	return v, err
}

func (s *Service) reelNumber(tx *store.Tx, number string) (Reel, bool) {
	number = code(number)
	return s.reels.First(tx, func(r Reel) bool { return r.Number == number })
}

// nextNumber gives the next free reel number of a kind, such as S00012.
func (s *Service) nextNumber(tx *store.Tx, step string) string {
	letter := map[string]string{"": "F", Print: "P", Lam1: "L", Lam2: "M", Slit: "S"}[step]
	for n := s.reels.Count(tx, func(r Reel) bool { return r.Step == step }) + 1; ; n++ {
		number := fmt.Sprintf("%s%05d", letter, n)
		if _, taken := s.reelNumber(tx, number); !taken {
			return number
		}
	}
}

// FilmInput is a receipt of equal film reels.
type FilmInput struct {
	FilmID   int64
	Supplier string
	Lot      string
	Width    float64
	Metres   float64 // of one reel; or Kg
	Kg       float64
	Count    int64
	Place    string
}

// Receive adds film reels to the stock and returns their numbers.
func (s *Service) Receive(actor string, in FilmInput) (numbers []string, err error) {
	if (in.Metres > 0) == (in.Kg > 0) {
		return nil, fault.Invalid("metres", "Enter either the metres or the net weight of one reel.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		f, err := s.films.Get(tx, in.FilmID)
		if err != nil || !f.Active {
			return fault.Invalid("film_id", "Choose a film from the list.")
		}
		if in.Kg > 0 {
			in.Metres = float64(int64(Length(in.Kg, in.Width, f.GSM())))
		}
		if in.Metres < 1 {
			return fault.Invalid("metres", "The reel must hold at least one metre.")
		}
		for range in.Count {
			r := Reel{
				Number: s.nextNumber(tx, ""), FilmID: f.ID, Supplier: in.Supplier, Lot: in.Lot, Width: in.Width, GSM: f.GSM(),
				Start: in.Metres, Metres: in.Metres, Status: Free, Place: in.Place,
			}
			if err := s.reels.Insert(tx, &r); err != nil {
				return err
			}
			if err := s.note(tx, actor, "received", "reel", r.ID, "%s, lot %s, %g mm, %.0f m", in.Supplier, in.Lot, r.Width, r.Metres); err != nil {
				return err
			}
			numbers = append(numbers, r.Number)
		}
		return nil
	})
	return numbers, err
}

// onReel loads a reel, lets fn alter it, saves it and writes the history.
func (s *Service) onReel(actor string, id int64, action string, fn func(tx *store.Tx, r *Reel) (string, error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.reels.Get(tx, id)
		if err != nil {
			return err
		}
		text, err := fn(tx, &r)
		if err != nil {
			return err
		}
		if err := s.reels.Update(tx, &r); err != nil {
			return err
		}
		return s.note(tx, actor, action, "reel", id, "%s", text)
	})
}

// MoveReel records a new place.
func (s *Service) MoveReel(actor string, id int64, place string) error {
	return s.onReel(actor, id, "moved", func(_ *store.Tx, r *Reel) (string, error) {
		if r.Status != Free && r.Status != Held {
			return "", fault.Invalid("", "Reel %s is not in stock.", r.Number)
		}
		r.Place = place
		return "to " + place, nil
	})
}

// Hold blocks a reel. With all set it also blocks every reel made of it, and
// reports the reels that were already delivered.
func (s *Service) Hold(actor string, id int64, why string, all bool) (held int, gone, mounted []string, err error) {
	if why == "" {
		return 0, nil, nil, fault.Invalid("reason", "Write down what is wrong.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		x := s.index(tx)
		first, ok := x.reels[id]
		if !ok {
			return store.ErrNotFound
		}
		if !all && first.Status != Free {
			return fault.Invalid("", "Only a reel in stock can be put on hold. This one is: %s.", first.StatusText())
		}
		ids := []int64{id}
		if all {
			ids = append(ids, x.forward(id)...)
		}
		for _, n := range ids {
			r := x.reels[n]
			switch r.Status {
			case Delivered:
				gone = append(gone, r.Number)
			case Mounted:
				mounted = append(mounted, r.Number)
			case Free:
				r.Status, r.Note = Held, why
				held++
				if err := s.reels.Update(tx, &r); err != nil {
					return err
				}
				if err := s.note(tx, actor, "put on hold", "reel", n, "%s", why); err != nil {
					return err
				}
			}
		}
		if held+len(gone)+len(mounted) == 0 {
			return fault.Invalid("", "No reel in stock was found.")
		}
		return nil
	})
	return held, gone, mounted, err
}

// ReleaseReel ends a hold.
func (s *Service) ReleaseReel(actor string, id int64, why string) error {
	return s.onReel(actor, id, "released", func(_ *store.Tx, r *Reel) (string, error) {
		if r.Status != Held {
			return "", fault.Invalid("", "Reel %s is not on hold.", r.Number)
		}
		if why == "" {
			return "", fault.Invalid("reason", "Write down what was checked.")
		}
		r.Status, r.Note = Free, ""
		return why, nil
	})
}

// ScrapReel writes off what is left on a reel.
func (s *Service) ScrapReel(actor string, id int64, why string) error {
	return s.onReel(actor, id, "scrapped", func(_ *store.Tx, r *Reel) (string, error) {
		if r.Status != Free && r.Status != Held {
			return "", fault.Invalid("", "Only a reel in stock can be scrapped. This one is: %s.", r.StatusText())
		}
		if why == "" {
			return "", fault.Invalid("reason", "Write down why it is scrapped.")
		}
		r.Status, r.Note, r.EndedAt = Scrapped, why, time.Now().UTC()
		return fmt.Sprintf("%.0f m, %.1f kg, %s", r.Metres, r.Kg(), why), nil
	})
}

// Find returns the address of the record with this number, or "".
func (s *Service) Find(q string) (to string, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if r, ok := s.reelNumber(tx, q); ok {
			to = fmt.Sprintf("/reels/%d", r.ID)
		} else if j, ok := s.jobs.First(tx, func(j Job) bool { return j.Number == code(q) }); ok {
			to = fmt.Sprintf("/jobs/%d", j.ID)
		}
		return nil
	})
	return to, err
}
