package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/domain"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/web"
)

type jobListPage struct {
	F      *web.Form
	Rows   []domain.JobView
	Pager  web.Pager
	States []web.Option
}

func (s *server) jobList(c *web.Ctx) error {
	list, err := s.svc.Jobs(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := jobListPage{F: queryForm(c, "q", "state"), States: []web.Option{
		{Value: "late", Label: "Late"}, {Value: domain.OnHold, Label: "On hold"}, {Value: domain.Closed, Label: "Closed"},
		{Value: domain.Cancelled, Label: "Cancelled"}, {Value: "all", Label: "All jobs"},
	}}
	d.Rows, d.Pager = web.Paginate(c, list, 25)
	return c.Render("jobs", "Jobs", d)
}

type jobPage struct {
	domain.JobView
	Machines map[string][]domain.Machine // by step
}

func (s *server) jobView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d := jobPage{Machines: map[string][]domain.Machine{}}
	if d.JobView, err = s.svc.JobByID(id); err != nil {
		return err
	}
	list, err := s.svc.Machines(true)
	if err != nil {
		return err
	}
	for _, step := range d.Steps() {
		for _, m := range list {
			if m.Process == domain.ProcessOf(step) {
				d.Machines[step] = append(d.Machines[step], m)
			}
		}
	}
	return c.Render("job", d.Number, d)
}

func (s *server) jobEditor() editor {
	return editor{
		page: "job_form", noun: "job", list: "/jobs",
		load: func(_ *web.Ctx, id int64) (map[string]string, error) {
			if id == 0 {
				return map[string]string{"printed": "on", "over_pct": "10", "ink": "1", "adhesive": "1.8", "cure_hours": "24"}, nil
			}
			j, err := s.svc.JobByID(id)
			v := map[string]string{
				"number": j.Number, "customer": j.Customer, "product": j.Product, "ordered_kg": number(j.OrderedKg), "over_pct": web.FormatFloat(j.OverPct),
				"due": web.FormatDate(j.Due), "printed": web.Checked(j.Printed), "ink": web.FormatFloat(j.Ink), "adhesive": web.FormatFloat(j.Adhesive),
				"cure_hours": web.FormatFloat(j.CureHours), "web_width": number(j.WebWidth), "lanes": whole(j.Lanes), "reel_width": number(j.ReelWidth), "note": j.Note,
			}
			for i, f := range j.Films {
				v["film"+strconv.Itoa(i+1)] = web.IDString(f)
			}
			return v, err
		},
		opts: func(*web.Form, int64) (map[string]any, error) {
			list, err := s.svc.Films("", true)
			var films []web.Option
			for _, f := range list {
				films = append(films, web.Option{Value: web.IDString(f.ID), Label: fmt.Sprintf("%s, %s, %.4g g/m²", f.Code, f.Name, f.GSM())})
			}
			return map[string]any{"Films": films}, err
		},
		save: func(c *web.Ctx, id int64, f *web.Form) (int64, error) {
			in := domain.Job{
				Number:    f.Text("number", "Job number", 20, false),
				Customer:  f.Text("customer", "Customer", 100, true),
				Product:   f.Text("product", "Product", 120, true),
				OrderedKg: f.Float("ordered_kg", "Ordered weight", 1, 1_000_000, true),
				OverPct:   f.Float("over_pct", "Over-delivery", 0, 100, true),
				Due:       f.Date("due", "Due", true),
				Printed:   f.Bool("printed"),
				Ink:       f.Float("ink", "Dry ink", 0, 50, false),
				Adhesive:  f.Float("adhesive", "Dry adhesive", 0, 50, false),
				CureHours: f.Float("cure_hours", "Curing time", 0, 1000, false),
				WebWidth:  f.Float("web_width", "Web width", 50, 5000, true),
				Lanes:     f.Int("lanes", "Lanes", 1, 200, true),
				ReelWidth: f.Float("reel_width", "Width of a finished reel", 5, 5000, true),
				Note:      f.Text("note", "Note", 500, false),
			}
			one, two, three := f.ID("film1", "Printed film", true), f.ID("film2", "Second film", false), f.ID("film3", "Third film", false)
			if f.OK() && two == 0 && three != 0 {
				f.Fail("film2", "Choose the second film before the third.")
			}
			if !f.OK() {
				return id, nil
			}
			for _, x := range []int64{one, two, three} {
				if x != 0 {
					in.Films = append(in.Films, x)
				}
			}
			if !in.Printed {
				in.Ink = 0
			}
			return s.svc.SaveJob(c.Actor(), id, in)
		},
	}
}

func (s *server) jobStatus(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	status := f.Choice("status", "State", []web.Option{{Value: domain.Open}, {Value: domain.OnHold}, {Value: domain.Closed}, {Value: domain.Cancelled}}, true)
	text := f.Text("reason", "Reason", 300, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/jobs/%d", id), "Saved.", s.svc.SetJobStatus(c.Actor(), id, status, text)
}

func (s *server) runStart(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	step, machine := f.Text("step", "Step", 10, true), f.ID("machine_id", "Machine", true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	run, err := s.svc.StartRun(c.Actor(), id, step, machine)
	return path("/runs/%d", run), "Started. Load the first reel.", err
}

func (s *server) deliver(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	ref := f.Text("ref", "Delivery note", 60, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	var reels []int64
	for _, v := range f.Values["reel"] {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return "", "", fault.Invalid("", "The list could not be read.")
		}
		reels = append(reels, n)
	}
	d, err := s.svc.Deliver(c.Actor(), id, reels, ref, f.Bool("more") && c.User.Can("supervisor"))
	return path("/deliveries/%d", d), "The reels are booked out.", err
}

type deliveryPage struct {
	F     *web.Form
	Rows  []domain.DeliveryView
	Pager web.Pager
}

func (s *server) deliveryList(c *web.Ctx) error {
	list, err := s.svc.Deliveries(c.Query("q"))
	if err != nil {
		return err
	}
	d := deliveryPage{F: queryForm(c, "q")}
	d.Rows, d.Pager = web.Paginate(c, list, 25)
	return c.Render("deliveries", "Deliveries", d)
}

func (s *server) deliveryView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.DeliveryByID(id)
	if err != nil {
		return err
	}
	return c.Render("delivery", "Delivery "+v.Ref, v)
}

type apiStep struct {
	Step   string  `json:"step"`
	Need   float64 `json:"need_m"`
	Good   float64 `json:"good_m"`
	Waste  float64 `json:"waste_m"`
	Active int     `json:"running"`
}

type apiJobItem struct {
	Number    string    `json:"number"`
	Customer  string    `json:"customer"`
	Product   string    `json:"product"`
	Status    string    `json:"status"`
	Due       string    `json:"due"`
	Ordered   float64   `json:"ordered_kg"`
	Finished  float64   `json:"finished_kg"`
	Delivered float64   `json:"delivered_kg"`
	Yield     float64   `json:"yield_pct"`
	Steps     []apiStep `json:"steps"`
}

func round(v float64) float64 {
	n, _ := strconv.ParseFloat(fixed(v, 1), 64)
	return n
}

func jobJSON(j domain.JobView) apiJobItem {
	out := apiJobItem{
		Number: j.Number, Customer: j.Customer, Product: j.Product, Status: strings.ToLower(j.StatusText()), Due: web.FormatDate(j.Due),
		Ordered: j.OrderedKg, Finished: round(j.FinishedKg), Delivered: round(j.SentKg), Yield: round(j.Yield()), Steps: []apiStep{},
	}
	for _, v := range j.StepViews {
		out.Steps = append(out.Steps, apiStep{v.Step, round(v.Need), round(v.Good), round(v.Waste), v.Running})
	}
	return out
}

// apiJobs lists open jobs; q and state work as on the page.
func (s *server) apiJobs(c *web.Ctx) error {
	list, err := s.svc.Jobs(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([]apiJobItem, 0, len(list))
	for _, j := range list {
		out = append(out, jobJSON(j))
	}
	return c.JSON(200, map[string]any{"jobs": out})
}

func (s *server) apiJob(c *web.Ctx) error {
	j, err := s.svc.JobByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	return c.JSON(200, jobJSON(j))
}
