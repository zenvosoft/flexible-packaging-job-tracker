package handlers

import (
	"fmt"
	"strings"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/domain"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/web"
)

type runListPage struct {
	F      *web.Form
	Rows   []domain.RunView
	Pager  web.Pager
	States []web.Option
	Export string
}

func (s *server) runs(c *web.Ctx) ([]domain.RunView, error) {
	from, end := dates(c)
	return s.svc.Runs(c.Query("q"), c.Query("state"), from, end)
}

func (s *server) runList(c *web.Ctx) error {
	list, err := s.runs(c)
	if err != nil {
		return err
	}
	d := runListPage{F: queryForm(c, "q", "state", "from", "to"), States: []web.Option{{Value: "all", Label: "Also finished runs"}}, Export: export(c, "/runs/export.csv")}
	d.Rows, d.Pager = web.Paginate(c, list, 25)
	return c.Render("runs", "Runs", d)
}

func (s *server) runExport(c *web.Ctx) error {
	list, err := s.runs(c)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{
			web.IDString(r.ID), r.Job.Number, r.Job.Product, r.StepText(), r.Machine.Name, r.Operator, stamp(r.CreatedAt), stamp(r.EndedAt),
			fixed(r.Taken(1), 0), fixed(r.Taken(2), 0), fixed(r.Good(), 0), fixed(r.Wasted(), 0), fixed(r.Gap(), 0), fixed(r.WastePct(), 2), r.Note,
		})
	}
	return c.CSV("runs.csv", []string{
		"run", "job", "product", "step", "machine", "operator", "start_utc", "end_utc", "used_m", "second_film_m", "good_m", "waste_m", "unexplained_m", "waste_pct", "note",
	}, rows)
}

type runPage struct {
	domain.RunView
	Reasons []string
	From    string // what belongs on unwind 1
	With    string // what belongs on unwind 2
	Offer   []domain.ReelView
	Offer2  []domain.ReelView
}

func (s *server) runView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d := runPage{Reasons: domain.WasteReasons}
	if d.RunView, err = s.svc.RunByID(id); err != nil {
		return err
	}
	if d.Running() {
		list, err := s.svc.Reels(domain.ReelFilter{State: domain.Free})
		if err != nil {
			return err
		}
		before, first, second := d.Job.Before(d.Step), d.Job.Films[0], d.Job.SecondFilm(d.Step)
		for i := len(list) - 1; i >= 0; i-- { // the oldest first
			r := list[i]
			switch {
			case r.Width < d.Job.WebWidth:
			case before == "" && r.FilmID == first, before != "" && r.JobID == d.JobID && r.Step == before && (d.Step != domain.Slit || !r.Curing()):
				d.Offer = append(d.Offer, r)
			}
			if r.Width >= d.Job.WebWidth && second != 0 && r.FilmID == second {
				d.Offer2 = append(d.Offer2, r)
			}
		}
		film := func(id int64) (string, error) {
			f, err := s.svc.FilmByID(id)
			return "Film " + f.Code + ", " + f.Name, err
		}
		if d.From = "A reel of this job from " + strings.ToLower(domain.StepName(before)); before == "" {
			if d.From, err = film(first); err != nil {
				return err
			}
		}
		if second != 0 {
			if d.With, err = film(second); err != nil {
				return err
			}
		}
	}
	return c.Render("run", d.StepText()+" of "+d.Job.Number, d)
}

func (s *server) runLoad(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	n, unwind := f.Text("number", "Reel", 20, true), f.Int("unwind", "Unwind", 1, 2, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/runs/%d", id), "Loaded.", s.svc.LoadReel(c.Actor(), id, n, unwind)
}

func (s *server) runOff(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	unwind, rest := f.Int("unwind", "Unwind", 1, 2, true), f.Float("rest", "Metres left", 0, maxMetres, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/runs/%d", id), "Taken off.", s.svc.UnloadReel(c.Actor(), id, unwind, rest)
}

func (s *server) runOutput(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	metres, splices := f.Float("metres", "Good metres", 1, maxMetres, true), f.Int("splices", "Splices", 0, 100, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	numbers, _, err := s.svc.Output(c.Actor(), id, metres, splices, "")
	return path("/runs/%d", id), "Made: " + strings.Join(numbers, ", ") + ".", err
}

func (s *server) runCorrect(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	no, metres := f.Int("no", "Output", 1, 100000, true), f.Float("metres", "Good metres", 1, maxMetres, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/runs/%d", id), "Corrected.", s.svc.Correct(c.Actor(), id, int(no), metres)
}

func (s *server) runWaste(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	metres, reason := f.Float("metres", "Metres of waste", 0.1, maxMetres, true), f.Text("reason", "Reason", 60, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	_, err := s.svc.AddWaste(c.Actor(), id, metres, reason, "")
	return path("/runs/%d", id), "Waste recorded.", err
}

func (s *server) runFinish(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	rest := [2]float64{f.Float("rest1", "Metres left on unwind 1", 0, maxMetres, false), f.Float("rest2", "Metres left on unwind 2", 0, maxMetres, false)}
	text := f.Text("note", "Note", 300, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/runs/%d", id), "The run is finished.", s.svc.Finish(c.Actor(), id, rest, text)
}

func (s *server) receivePage(c *web.Ctx, f *web.Form) error {
	list, err := s.svc.Films("", true)
	if err != nil {
		return err
	}
	var films []web.Option
	for _, x := range list {
		films = append(films, web.Option{Value: web.IDString(x.ID), Label: x.Code + ", " + x.Name})
	}
	d := map[string]any{"F": f, "Films": films}
	if f.OK() {
		return c.Render("receive", "Receive film", d)
	}
	return c.RenderInvalid("receive", "Receive film", d)
}

func (s *server) receiveForm(c *web.Ctx) error {
	return s.receivePage(c, web.NewForm(map[string]string{"count": "1"}))
}

func (s *server) receive(c *web.Ctx) error {
	f := c.Form()
	in := domain.FilmInput{
		FilmID:   f.ID("film_id", "Film", true),
		Supplier: f.Text("supplier", "Supplier", 100, true),
		Lot:      f.Text("lot", "Supplier lot", 60, true),
		Width:    f.Float("width", "Width", 50, 5000, true),
		Metres:   f.Float("metres", "Metres", 0, maxMetres, false),
		Kg:       f.Float("kg", "Net weight", 0, 20000, false),
		Count:    f.Int("count", "Number of reels", 1, 100, true),
		Place:    f.Text("place", "Place", 40, false),
	}
	if f.OK() {
		numbers, err := s.svc.Receive(c.Actor(), in)
		if err == nil {
			return c.Redirect("/reels?kind=film", "ok", fmt.Sprintf("Received: %s. Write the numbers on the reels or print the labels.", strings.Join(numbers, ", ")))
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.receivePage(c, f)
}

type reelListPage struct {
	F      *web.Form
	Rows   []domain.ReelView
	Pager  web.Pager
	Kinds  []web.Option
	States []web.Option
	Export string
}

func reelFilter(c *web.Ctx) domain.ReelFilter {
	return domain.ReelFilter{Q: c.Query("q"), Kind: c.Query("kind"), State: c.Query("state")}
}

func (s *server) reelList(c *web.Ctx) error {
	list, err := s.svc.Reels(reelFilter(c))
	if err != nil {
		return err
	}
	d := reelListPage{
		F: queryForm(c, "q", "kind", "state"), Export: export(c, "/reels/export.csv"),
		Kinds: []web.Option{{Value: "film", Label: "Film"}, {Value: domain.Print, Label: "Printed"}, {Value: "lam", Label: "Laminated"}, {Value: domain.Slit, Label: "Finished"}},
		States: []web.Option{
			{Value: domain.Free, Label: "In stock"}, {Value: "curing", Label: "Curing"}, {Value: domain.Mounted, Label: "On a machine"}, {Value: domain.Held, Label: "On hold"},
			{Value: domain.Used, Label: "Used up"}, {Value: domain.Delivered, Label: "Delivered"}, {Value: domain.Scrapped, Label: "Scrapped"}, {Value: "all", Label: "All reels"},
		},
	}
	d.Rows, d.Pager = web.Paginate(c, list, 25)
	return c.Render("reels", "Reels", d)
}

func (s *server) reelExport(c *web.Ctx) error {
	list, err := s.svc.Reels(reelFilter(c))
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{
			r.Number, r.KindText(), r.Title(), r.Job.Number, r.Supplier, r.Lot, fixed(r.Width, 1), fixed(r.GSM, 2), fixed(r.Start, 0), fixed(r.Metres, 0),
			fixed(r.Kg(), 2), whole(r.Splices), r.StatusText(), r.Place, stamp(r.CreatedAt), r.Note,
		})
	}
	return c.CSV("reels.csv", []string{"number", "kind", "name", "job", "supplier", "lot", "width_mm", "gsm", "start_m", "left_m", "left_kg", "splices", "status", "place", "made_utc", "note"}, rows)
}

func (s *server) reelView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ReelByID(id)
	if err != nil {
		return err
	}
	return c.Render("reel", "Reel "+v.Number, v)
}

func (s *server) reelLabel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.ReelByID(id)
	if err != nil {
		return err
	}
	list := []domain.ReelView{v.ReelView}
	if v.Run != nil && v.Step == domain.Slit { // one label for each reel of the cut
		for _, o := range v.Run.OutsV {
			for _, r := range o.List {
				if r.ID == id {
					list = o.List
				}
			}
		}
	}
	type label struct {
		domain.ReelView
		Code domain.Barcode
	}
	var labels []label
	for _, r := range list {
		labels = append(labels, label{r, domain.Encode(r.Number)})
	}
	return c.Render("labels", "Labels", map[string]any{"Labels": labels, "Back": path("/reels/%d", id)})
}

func (s *server) reelMove(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	place := f.Text("place", "Place", 40, true)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/reels/%d", id), "Moved.", s.svc.MoveReel(c.Actor(), id, place)
}

func (s *server) reelHold(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	why := f.Text("reason", "Reason", 300, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	held, gone, mounted, err := s.svc.Hold(c.Actor(), id, why, f.Bool("all"))
	text := fmt.Sprintf("%d on hold.", held)
	if len(mounted) > 0 {
		text += " On a machine now, stop it: " + strings.Join(mounted, ", ") + "."
	}
	if len(gone) > 0 {
		text += " Already delivered: " + strings.Join(gone, ", ") + "."
	}
	return path("/reels/%d", id), text, err
}

func (s *server) reelRelease(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	why := f.Text("reason", "Reason", 300, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/reels/%d", id), "Released.", s.svc.ReleaseReel(c.Actor(), id, why)
}

func (s *server) reelScrap(c *web.Ctx, id int64, f *web.Form) (string, string, error) {
	why := f.Text("reason", "Reason", 300, false)
	if err := invalid(f); err != nil {
		return "", "", err
	}
	return path("/reels/%d", id), "Scrapped.", s.svc.ScrapReel(c.Actor(), id, why)
}

type apiReelItem struct {
	Number   string  `json:"number"`
	Kind     string  `json:"kind"`
	Name     string  `json:"name"`
	Job      string  `json:"job,omitempty"`
	Supplier string  `json:"supplier,omitempty"`
	Lot      string  `json:"lot,omitempty"`
	Width    float64 `json:"width_mm"`
	Metres   float64 `json:"metres"`
	Kg       float64 `json:"kg"`
	Status   string  `json:"status"`
}

func reelJSON(r domain.ReelView) apiReelItem {
	return apiReelItem{r.Number, strings.ToLower(r.KindText()), r.Title(), r.Job.Number, r.Supplier, r.Lot, r.Width, round(r.Metres), round(r.Kg()), r.Status}
}

func reelsJSON(list []domain.ReelView) []apiReelItem {
	out := make([]apiReelItem, 0, len(list))
	for _, r := range list {
		out = append(out, reelJSON(r))
	}
	return out
}

// apiReel returns a reel with its trace in both directions.
func (s *server) apiReel(c *web.Ctx) error {
	v, err := s.svc.ReelByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	sent := []map[string]string{}
	for _, d := range v.Deliveries {
		sent = append(sent, map[string]string{"ref": d.Ref, "customer": d.Job.Customer, "job": d.Job.Number, "at": stamp(d.CreatedAt)})
	}
	return c.JSON(200, map[string]any{"reel": reelJSON(v.ReelView), "made_of": reelsJSON(v.From), "went_into": reelsJSON(v.Into), "deliveries": sent})
}

// apiRuns lists what runs now, so that a machine finds its run.
func (s *server) apiRuns(c *web.Ctx) error {
	from, end := dates(c)
	list, err := s.svc.Runs(c.Query("q"), "", from, end)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(list))
	for _, r := range list {
		out = append(out, map[string]any{"id": r.ID, "machine": r.Machine.Name, "job": r.Job.Number, "step": r.Step, "good_m": round(r.Good()), "waste_m": round(r.Wasted()), "started": stamp(r.CreatedAt)})
	}
	return c.JSON(200, map[string]any{"runs": out})
}

type countInput struct {
	Metres  float64 `json:"metres"`
	Splices int64   `json:"splices"`
	Reason  string  `json:"reason"`
	Ref     string  `json:"ref"`
}

func (s *server) readCount(c *web.Ctx) (id int64, in countInput, err error) {
	if id, err = c.PathID(); err != nil {
		return id, in, err
	}
	if err = c.ReadJSON(&in); err != nil {
		return id, in, err
	}
	if in.Metres > maxMetres || in.Splices < 0 || in.Splices > 100 || in.Ref == "" || len(in.Ref) > 80 {
		err = fault.Invalid("", "Send metres and a ref that is unique for this count.")
	}
	return id, in, err
}

func status(again bool) int {
	if again {
		return 200
	}
	return 201
}

func (s *server) apiOutput(c *web.Ctx) error {
	id, in, err := s.readCount(c)
	if err != nil {
		return err
	}
	numbers, again, err := s.svc.Output(c.Actor(), id, in.Metres, in.Splices, in.Ref)
	if err != nil {
		return err
	}
	if numbers == nil {
		numbers = []string{}
	}
	return c.JSON(status(again), map[string]any{"reels": numbers, "repeated": again})
}

func (s *server) apiWaste(c *web.Ctx) error {
	id, in, err := s.readCount(c)
	if err != nil {
		return err
	}
	again, err := s.svc.AddWaste(c.Actor(), id, in.Metres, in.Reason, in.Ref)
	if err != nil {
		return err
	}
	return c.JSON(status(again), map[string]any{"repeated": again})
}
