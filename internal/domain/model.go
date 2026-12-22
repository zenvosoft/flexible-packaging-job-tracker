// Package domain holds the rules of a flexible packaging plant: films, jobs
// with their laminate structure, machine runs, and reels with their parents.
// It knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/audit"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
)

// Steps of a job. Every job has the steps that its structure needs.
const (
	Print = "print"
	Lam1  = "lam1"
	Lam2  = "lam2"
	Slit  = "slit"
)

// StepName is a step in words.
func StepName(step string) string {
	switch step {
	case Print:
		return "Printing"
	case Lam1:
		return "Lamination"
	case Lam2:
		return "Second lamination"
	case Slit:
		return "Slitting"
	}
	return step
}

// Processes are the kinds of machine. The position + 1 is the address of the
// waste allowances of a process.
var Processes = []string{Print, "lam", Slit}

// ProcessOf is the kind of machine that a step runs on.
func ProcessOf(step string) string {
	if step == Lam1 || step == Lam2 {
		return "lam"
	}
	return step
}

// ProcessName is a kind of machine in words.
func ProcessName(p string) string {
	switch p {
	case Print:
		return "Printing"
	case "lam":
		return "Lamination"
	case Slit:
		return "Slitting"
	}
	return p
}

// WasteReasons are offered at the machine.
var WasteReasons = []string{
	"Set-up", "Register", "Colour or print fault", "Splice or web break", "Adhesive or coating", "Wrinkles or tunnelling",
	"Curl or tension", "Film fault", "Edge or slitting fault", "Power or machine stop", "Other",
}

// Film is a web material that is bought.
type Film struct {
	store.Meta
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Thickness float64 `json:"thickness"` // micrometres
	Density   float64 `json:"density"`   // g/cm3
	Active    bool    `json:"active"`
}

// GSM is the weight of a square metre in grams: micrometres x g/cm3.
func (f Film) GSM() float64 { return f.Thickness * f.Density }

// Machine is a press, laminator or slitter.
type Machine struct {
	store.Meta
	Name    string `json:"name"`
	Process string `json:"process"`
	Active  bool   `json:"active"`
}

// ProcessText is the process in words.
func (m Machine) ProcessText() string { return ProcessName(m.Process) }

// Norm is the planned waste of a process, and how exact a run must balance.
type Norm struct {
	store.Meta
	Process   string  `json:"process"`
	Setup     float64 `json:"setup"`     // metres for each job step
	Waste     float64 `json:"waste"`     // % while running
	Tolerance float64 `json:"tolerance"` // % of the used length that may stay unexplained
}

// ProcessText is the process in words.
func (n Norm) ProcessText() string { return ProcessName(n.Process) }

// No is the address of the norm.
func (n Norm) No() int {
	for i, p := range Processes {
		if p == n.Process {
			return i + 1
		}
	}
	return 0
}

// Job states.
const (
	Open      = "open"
	OnHold    = "hold"
	Closed    = "closed"
	Cancelled = "cancelled"
)

// Job is an order for finished reels of one product.
type Job struct {
	store.Meta
	Number    string    `json:"number"`
	Customer  string    `json:"customer"`
	Product   string    `json:"product"`
	OrderedKg float64   `json:"ordered_kg"`
	OverPct   float64   `json:"over_pct"`
	Due       time.Time `json:"due"`
	Films     []int64   `json:"films"` // plies from the outside to the inside
	Printed   bool      `json:"printed"`
	Ink       float64   `json:"ink"`      // dry ink, g/m2
	Adhesive  float64   `json:"adhesive"` // dry adhesive for each lamination, g/m2
	CureHours float64   `json:"cure_hours"`
	WebWidth  float64   `json:"web_width"` // mm
	Lanes     int64     `json:"lanes"`
	ReelWidth float64   `json:"reel_width"` // mm
	Status    string    `json:"status"`
	Note      string    `json:"note"`
	EndedAt   time.Time `json:"ended_at"`
}

// Steps lists what the job needs, in order.
func (j Job) Steps() []string {
	var out []string
	if j.Printed {
		out = append(out, Print)
	}
	if len(j.Films) > 1 {
		out = append(out, Lam1)
	}
	if len(j.Films) > 2 {
		out = append(out, Lam2)
	}
	return append(out, Slit)
}

// Before is the step whose reels go into this one, or "" when it takes film.
func (j Job) Before(step string) string {
	last := ""
	for _, s := range j.Steps() {
		if s == step {
			return last
		}
		last = s
	}
	return ""
}

// SecondFilm is the film on the second unwind of a lamination, or 0.
func (j Job) SecondFilm(step string) int64 {
	switch {
	case step == Lam1 && len(j.Films) > 1:
		return j.Films[1]
	case step == Lam2 && len(j.Films) > 2:
		return j.Films[2]
	}
	return 0
}

// Trim is the edge that slitting takes off the planned web, in mm.
func (j Job) Trim() float64 { return j.WebWidth - float64(j.Lanes)*j.ReelWidth }

// StatusText is the state in words.
func (j Job) StatusText() string {
	switch {
	case j.Status == OnHold:
		return "On hold"
	case j.Status == Closed:
		return "Closed"
	case j.Status == Cancelled:
		return "Cancelled"
	case j.Late():
		return "Late"
	}
	return "Open"
}

// StatusKind is the badge colour.
func (j Job) StatusKind() string {
	switch {
	case j.Status == OnHold:
		return "warn"
	case j.Status == Closed:
		return "good"
	case j.Status == Cancelled:
		return "muted"
	case j.Late():
		return "bad"
	}
	return "info"
}

// Late reports whether an open job is past its due date.
func (j Job) Late() bool { return j.Status == Open && j.Due.Before(Today()) }

// Reel states.
const (
	Free      = "free"
	Mounted   = "mounted"
	Held      = "held"
	Used      = "used"
	Delivered = "delivered"
	Scrapped  = "scrapped"
)

// Reel is one reel of film, or of a web that a run made.
type Reel struct {
	store.Meta
	Number   string    `json:"number"`
	FilmID   int64     `json:"film_id"` // bought film only
	Supplier string    `json:"supplier"`
	Lot      string    `json:"lot"`
	JobID    int64     `json:"job_id"` // made reels only
	RunID    int64     `json:"run_id"`
	Step     string    `json:"step"` // the step that made it, "" for film
	Parents  []int64   `json:"parents"`
	Lane     int64     `json:"lane"`
	Width    float64   `json:"width"` // mm
	GSM      float64   `json:"gsm"`
	Start    float64   `json:"start"`  // metres when it came or was made
	Metres   float64   `json:"metres"` // metres that are left on it
	Splices  int64     `json:"splices"`
	Status   string    `json:"status"`
	Place    string    `json:"place"`
	Note     string    `json:"note"`
	EndedAt  time.Time `json:"ended_at"`
}

// Kg is the weight of what is left, without the core.
func (r Reel) Kg() float64 { return Weight(r.Metres, r.Width, r.GSM) }

// StartKg is the weight when the reel came or was made.
func (r Reel) StartKg() float64 { return Weight(r.Start, r.Width, r.GSM) }

// KindText says what the reel is.
func (r Reel) KindText() string {
	switch r.Step {
	case Print:
		return "Printed"
	case Lam1:
		return "Laminated"
	case Lam2:
		return "Laminated twice"
	case Slit:
		return "Finished"
	}
	return "Film"
}

// StatusText is the state in words.
func (r Reel) StatusText() string {
	switch r.Status {
	case Free:
		return "In stock"
	case Mounted:
		return "On a machine"
	case Held:
		return "On hold"
	case Used:
		return "Used up"
	case Delivered:
		return "Delivered"
	}
	return "Scrapped"
}

// StatusKind is the badge colour.
func (r Reel) StatusKind() string {
	switch r.Status {
	case Free:
		return "good"
	case Mounted:
		return "info"
	case Held:
		return "bad"
	}
	return "muted"
}

// Load is a reel on an unwind of a machine.
type Load struct {
	ReelID  int64   `json:"reel_id"`
	Unwind  int64   `json:"unwind"` // 1 = the web, 2 = the film that is laminated to it
	Metres  float64 `json:"metres"` // on the reel when it was loaded
	Rest    float64 `json:"rest"`   // on the reel when it was taken off
	Off     bool    `json:"off"`
	Counted bool    `json:"counted"` // taken off and already a parent of a made reel
}

// Out is one made reel, or one cut over all lanes of a slitter.
type Out struct {
	Metres  float64   `json:"metres"`
	Splices int64     `json:"splices"`
	Reels   []int64   `json:"reels"`
	TrimKg  float64   `json:"trim_kg"`
	At      time.Time `json:"at"`
	By      string    `json:"by"`
	Ref     string    `json:"ref"` // from the API, so that a repeated message counts once
}

// Waste is a length that was taken out.
type Waste struct {
	Metres float64   `json:"metres"`
	Kg     float64   `json:"kg"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	By     string    `json:"by"`
	Ref    string    `json:"ref"`
}

// Run is the work on one job step on one machine.
type Run struct {
	store.Meta
	JobID     int64     `json:"job_id"`
	Step      string    `json:"step"`
	MachineID int64     `json:"machine_id"`
	Operator  string    `json:"operator"`
	Loads     []Load    `json:"loads"`
	Outs      []Out     `json:"outs"`
	Wastes    []Waste   `json:"wastes"`
	EndedAt   time.Time `json:"ended_at"`
	OpenKg    float64   `json:"open_kg"` // unexplained length as weight, set at the end
	Note      string    `json:"note"`
}

// Running reports whether the run is not finished.
func (r Run) Running() bool { return r.EndedAt.IsZero() }

// Taken is the length used from an unwind. What is still mounted counts only
// when it is taken off.
func (r Run) Taken(unwind int64) float64 {
	v := 0.0
	for _, l := range r.Loads {
		if l.Unwind == unwind && l.Off {
			v += l.Metres - l.Rest
		}
	}
	return v
}

// Good is the length of good web that the run made.
func (r Run) Good() float64 {
	v := 0.0
	for _, o := range r.Outs {
		v += o.Metres
	}
	return v
}

// Wasted is the length of recorded waste.
func (r Run) Wasted() float64 {
	v := 0.0
	for _, w := range r.Wastes {
		v += w.Metres
	}
	return v
}

// Gap is the length that was used but neither became good web nor waste.
func (r Run) Gap() float64 { return r.Taken(1) - r.Good() - r.Wasted() }

// WastePct is the recorded waste as a share of all web that ran.
func (r Run) WastePct() float64 { return ratio(r.Wasted(), r.Good()+r.Wasted()) * 100 }

// Speed is the good length per minute over the whole run.
func (r Run) Speed() float64 {
	end := r.EndedAt
	if end.IsZero() {
		end = time.Now()
	}
	return perMinute(r.Good(), end.Sub(r.CreatedAt).Minutes())
}

// Delivery is a set of finished reels that left the plant together.
type Delivery struct {
	store.Meta
	JobID int64   `json:"job_id"`
	Reels []int64 `json:"reels"`
	Kg    float64 `json:"kg"`
	Ref   string  `json:"ref"`
	By    string  `json:"by"`
}

// Service gives access to all records and rules.
type Service struct {
	db         *store.DB
	audit      *audit.Log
	films      *store.Table[Film, *Film]
	machines   *store.Table[Machine, *Machine]
	norms      *store.Table[Norm, *Norm]
	jobs       *store.Table[Job, *Job]
	reels      *store.Table[Reel, *Reel]
	runs       *store.Table[Run, *Run]
	deliveries *store.Table[Delivery, *Delivery]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, audit: log,
		films:      store.NewTable[Film](db, "films"),
		machines:   store.NewTable[Machine](db, "machines"),
		norms:      store.NewTable[Norm](db, "norms"),
		jobs:       store.NewTable[Job](db, "jobs"),
		reels:      store.NewTable[Reel](db, "reels"),
		runs:       store.NewTable[Run](db, "runs"),
		deliveries: store.NewTable[Delivery](db, "deliveries"),
	}
}

// Weight is the weight in kg of a web: metres x mm x g/m2 / 1,000,000.
func Weight(metres, width, gsm float64) float64 { return metres * width * gsm / 1e6 }

// Length is the length in metres of a web of this weight.
func Length(kg, width, gsm float64) float64 { return ratio(kg*1e6, width*gsm) }

// Before works backwards from the good length after a step to the length that
// must go into it.
func (n Norm) Before(good float64) float64 {
	return math.Ceil(ratio(good, 1-n.Waste/100) + n.Setup)
}

// Today is local midnight at the start of the current day.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// has is a case-insensitive "contains" for searches.
func has(text, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(text), strings.ToLower(q))
}

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func (s *Service) note(tx *store.Tx, actor, action, entity string, id int64, format string, args ...any) error {
	return s.audit.Add(tx, actor, action, entity, id, fmt.Sprintf(format, args...))
}

// put inserts a new record or replaces an existing one.
func put[T any, P store.Row[T]](tx *store.Tx, t *store.Table[T, P], v *T) error {
	if P(v).GetMeta().ID == 0 {
		return t.Insert(tx, v)
	}
	return t.Update(tx, v)
}

// norm returns the allowance of a process. Without a saved record nothing is
// planned for waste, because real figures depend on the plant.
func (s *Service) norm(tx *store.Tx, process string) Norm {
	if n, ok := s.norms.First(tx, func(n Norm) bool { return n.Process == process }); ok {
		return n
	}
	return Norm{Process: process, Tolerance: 1}
}
