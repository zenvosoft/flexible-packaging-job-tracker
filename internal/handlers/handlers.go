// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/domain"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/auth"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/store"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/web"
)

const maxMetres = 1_000_000

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /find", auth.Viewer, s.find)

	job := s.jobEditor()
	app.Page("GET /jobs", auth.Viewer, s.jobList)
	app.Page("GET /jobs/new", auth.Supervisor, job.show)
	app.Page("POST /jobs/new", auth.Supervisor, job.submit)
	app.Page("GET /jobs/{id}", auth.Viewer, s.jobView)
	app.Page("GET /jobs/{id}/edit", auth.Supervisor, job.show)
	app.Page("POST /jobs/{id}/edit", auth.Supervisor, job.submit)
	app.Page("POST /jobs/{id}/status", auth.Supervisor, action(s.jobStatus))
	app.Page("POST /jobs/{id}/start", auth.Operator, action(s.runStart))
	app.Page("POST /jobs/{id}/deliver", auth.Operator, action(s.deliver))

	app.Page("GET /runs", auth.Viewer, s.runList)
	app.Page("GET /runs/export.csv", auth.Viewer, s.runExport)
	app.Page("GET /runs/{id}", auth.Viewer, s.runView)
	app.Page("POST /runs/{id}/load", auth.Operator, action(s.runLoad))
	app.Page("POST /runs/{id}/off", auth.Operator, action(s.runOff))
	app.Page("POST /runs/{id}/output", auth.Operator, action(s.runOutput))
	app.Page("POST /runs/{id}/correct", auth.Operator, action(s.runCorrect))
	app.Page("POST /runs/{id}/waste", auth.Operator, action(s.runWaste))
	app.Page("POST /runs/{id}/finish", auth.Operator, action(s.runFinish))

	app.Page("GET /receive", auth.Operator, s.receiveForm)
	app.Page("POST /receive", auth.Operator, s.receive)
	app.Page("GET /reels", auth.Viewer, s.reelList)
	app.Page("GET /reels/export.csv", auth.Viewer, s.reelExport)
	app.Page("GET /reels/{id}", auth.Viewer, s.reelView)
	app.Page("GET /reels/{id}/label", auth.Viewer, s.reelLabel)
	app.Page("POST /reels/{id}/move", auth.Operator, action(s.reelMove))
	app.Page("POST /reels/{id}/hold", auth.Operator, action(s.reelHold))
	app.Page("POST /reels/{id}/release", auth.Supervisor, action(s.reelRelease))
	app.Page("POST /reels/{id}/scrap", auth.Supervisor, action(s.reelScrap))

	app.Page("GET /deliveries", auth.Viewer, s.deliveryList)
	app.Page("GET /deliveries/{id}", auth.Viewer, s.deliveryView)

	film := s.filmEditor()
	app.Page("GET /films", auth.Viewer, s.filmList)
	app.Page("GET /films/new", auth.Supervisor, film.show)
	app.Page("POST /films/new", auth.Supervisor, film.submit)
	app.Page("GET /films/{id}/edit", auth.Supervisor, film.show)
	app.Page("POST /films/{id}/edit", auth.Supervisor, film.submit)

	machine := s.machineEditor()
	app.Page("GET /machines", auth.Viewer, s.machineList)
	app.Page("GET /machines/new", auth.Supervisor, machine.show)
	app.Page("POST /machines/new", auth.Supervisor, machine.submit)
	app.Page("GET /machines/{id}/edit", auth.Supervisor, machine.show)
	app.Page("POST /machines/{id}/edit", auth.Supervisor, machine.submit)

	norm := s.normEditor()
	app.Page("GET /norms", auth.Viewer, s.normList)
	app.Page("GET /norms/{id}/edit", auth.Supervisor, norm.show)
	app.Page("POST /norms/{id}/edit", auth.Supervisor, norm.submit)

	app.Page("GET /reports", auth.Viewer, s.report)
	app.Page("GET /reports/jobs.csv", auth.Viewer, s.reportExport)

	app.API("GET /api/v1/jobs", auth.Viewer, s.apiJobs)
	app.API("GET /api/v1/jobs/{number}", auth.Viewer, s.apiJob)
	app.API("GET /api/v1/reels/{number}", auth.Viewer, s.apiReel)
	app.API("GET /api/v1/runs", auth.Viewer, s.apiRuns)
	app.API("POST /api/v1/runs/{id}/output", auth.Operator, s.apiOutput)
	app.API("POST /api/v1/runs/{id}/waste", auth.Operator, s.apiWaste)
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.DashboardData()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

type findPage struct {
	F     *web.Form
	Asked bool
	Reels []domain.ReelView
	Jobs  []domain.JobView
}

// find opens the page of a scanned number, or lists what matches, such as all
// reels of a supplier lot.
func (s *server) find(c *web.Ctx) error {
	d := findPage{F: queryForm(c, "q")}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		to, err := s.svc.Find(q)
		if err != nil {
			return err
		}
		if to != "" {
			return c.Redirect(to, "", "")
		}
		d.Asked = true
		if d.Reels, err = s.svc.Reels(domain.ReelFilter{Q: q, State: "all"}); err != nil {
			return err
		}
		if d.Jobs, err = s.svc.Jobs(q, "all"); err != nil {
			return err
		}
		d.Reels, d.Jobs = d.Reels[:min(100, len(d.Reels))], d.Jobs[:min(50, len(d.Jobs))]
	}
	return c.Render("find", "Scan or find", d)
}

func (s *server) filmList(c *web.Ctx) error {
	list, err := s.svc.Films(c.Query("q"), false)
	if err != nil {
		return err
	}
	return c.Render("films", "Films", map[string]any{"F": queryForm(c, "q"), "Rows": list})
}

func (s *server) filmEditor() editor {
	return editor{
		page: "film_form", noun: "film", list: "/films", back: func(int64) string { return "/films" },
		load: func(_ *web.Ctx, id int64) (map[string]string, error) {
			if id == 0 {
				return map[string]string{"active": "on"}, nil
			}
			f, err := s.svc.FilmByID(id)
			return map[string]string{"code": f.Code, "name": f.Name, "thickness": number(f.Thickness), "density": number(f.Density), "active": web.Checked(f.Active)}, err
		},
		save: func(c *web.Ctx, id int64, f *web.Form) (int64, error) {
			in := domain.Film{
				Code:      f.Text("code", "Code", 20, true),
				Name:      f.Text("name", "Name", 80, true),
				Thickness: f.Float("thickness", "Thickness", 1, 1000, true),
				Density:   f.Float("density", "Density", 0.1, 10, true),
				Active:    f.Bool("active"),
			}
			if !f.OK() {
				return id, nil
			}
			return s.svc.SaveFilm(c.Actor(), id, in)
		},
	}
}

func processOptions() (out []web.Option) {
	for _, p := range domain.Processes {
		out = append(out, web.Option{Value: p, Label: domain.ProcessName(p)})
	}
	return out
}

func (s *server) machineList(c *web.Ctx) error {
	list, err := s.svc.Machines(false)
	if err != nil {
		return err
	}
	return c.Render("machines", "Machines", list)
}

func (s *server) machineEditor() editor {
	return editor{
		page: "machine_form", noun: "machine", list: "/machines", back: func(int64) string { return "/machines" },
		load: func(_ *web.Ctx, id int64) (map[string]string, error) {
			if id == 0 {
				return map[string]string{"active": "on"}, nil
			}
			m, err := s.svc.MachineByID(id)
			return map[string]string{"name": m.Name, "process": m.Process, "active": web.Checked(m.Active)}, err
		},
		opts: func(*web.Form, int64) (map[string]any, error) {
			return map[string]any{"Processes": processOptions()}, nil
		},
		save: func(c *web.Ctx, id int64, f *web.Form) (int64, error) {
			in := domain.Machine{Name: f.Text("name", "Name", 60, true), Process: f.Choice("process", "Process", processOptions(), true), Active: f.Bool("active")}
			if !f.OK() {
				return id, nil
			}
			return s.svc.SaveMachine(c.Actor(), id, in)
		},
	}
}

func (s *server) normList(c *web.Ctx) error {
	list, err := s.svc.Norms()
	if err != nil {
		return err
	}
	return c.Render("norms", "Waste allowances", list)
}

func (s *server) normEditor() editor {
	find := func(id int64) (domain.Norm, error) {
		list, err := s.svc.Norms()
		if err == nil && (id < 1 || int(id) > len(list)) {
			err = store.ErrNotFound
		}
		if err != nil {
			return domain.Norm{}, err
		}
		return list[id-1], nil
	}
	return editor{
		page: "norm_form", noun: "waste allowance", list: "/norms", back: func(int64) string { return "/norms" },
		load: func(_ *web.Ctx, id int64) (map[string]string, error) {
			n, err := find(id)
			return map[string]string{"setup": web.FormatFloat(n.Setup), "waste": web.FormatFloat(n.Waste), "tolerance": web.FormatFloat(n.Tolerance)}, err
		},
		opts: func(_ *web.Form, id int64) (map[string]any, error) {
			n, err := find(id)
			return map[string]any{"Norm": n}, err
		},
		save: func(c *web.Ctx, id int64, f *web.Form) (int64, error) {
			n, err := find(id)
			if err != nil {
				return id, err
			}
			n.Setup = f.Float("setup", "Set-up", 0, 100000, true)
			n.Waste = f.Float("waste", "Running waste", 0, 80, true)
			n.Tolerance = f.Float("tolerance", "Tolerance", 0, 50, true)
			if !f.OK() {
				return id, nil
			}
			return id, s.svc.SaveNorm(c.Actor(), n)
		},
	}
}

type reportPage struct {
	F *web.Form
	domain.Report
	Pareto []web.Point
	Export string
}

func (s *server) report(c *web.Ctx) error {
	f, from, end := period(c)
	r, err := s.svc.ReportFor(from, end)
	if err != nil {
		return err
	}
	d := reportPage{F: f, Report: r, Export: export(c, "/reports/jobs.csv")}
	for _, x := range r.Reasons {
		d.Pareto = append(d.Pareto, web.Point{Label: x.Reason, Value: x.Kg, Text: fmt.Sprintf("%.1f kg, %.0f m", x.Kg, x.Metres)})
	}
	return c.Render("reports", "Waste and yield", d)
}

func (s *server) reportExport(c *web.Ctx) error {
	_, from, end := period(c)
	r, err := s.svc.ReportFor(from, end)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(r.Jobs))
	for _, j := range r.Jobs {
		rows = append(rows, []string{
			j.Number, j.Customer, j.Product, j.StatusText(), web.FormatDate(j.Due), fixed(j.OrderedKg, 1), fixed(j.FinishedKg, 1), fixed(j.SentKg, 1),
			fixed(j.WasteKg, 1), fixed(j.TrimKg, 1), fixed(j.GapKg, 1), fixed(j.ScrapKg, 1), fixed(j.Yield(), 2),
		})
	}
	return c.CSV("jobs.csv", []string{"job", "customer", "product", "status", "due", "ordered_kg", "finished_kg", "delivered_kg", "waste_kg", "trim_kg", "unexplained_kg", "scrapped_kg", "yield_pct"}, rows)
}

func dates(c *web.Ctx) (from, end time.Time) {
	read := func(name string) time.Time {
		t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	if from, end = read("from"), read("to"); !end.IsZero() {
		end = end.AddDate(0, 0, 1)
	}
	return from, end
}
