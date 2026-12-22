package handlers

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/domain"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/fault"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/web"
)

// recordPage is the data of an add or edit page. X holds select options and
// other data that only this page needs.
type recordPage struct {
	F      *web.Form
	New    bool
	Title  string
	Action string
	Back   string
	X      map[string]any
}

// editor serves the add and edit pages of one record type. The add page has no
// {id} in its address, the edit page has one.
type editor struct {
	page string // template
	noun string // "customer"
	list string // address of the list, such as /customers
	back func(id int64) string
	load func(c *web.Ctx, id int64) (map[string]string, error) // values of the form, id 0 for a new record
	opts func(f *web.Form, id int64) (map[string]any, error)   // may be nil
	save func(c *web.Ctx, id int64, f *web.Form) (int64, error)
}

func (e editor) data(c *web.Ctx, f *web.Form, id int64) (recordPage, error) {
	d := recordPage{F: f, New: id == 0, Action: c.R.URL.Path, Title: "Add " + e.noun, Back: e.list}
	if id != 0 {
		d.Title, d.Back = "Edit "+e.noun, e.after(id)
	}
	if e.opts == nil {
		return d, nil
	}
	var err error
	d.X, err = e.opts(f, id)
	return d, err
}

func (e editor) after(id int64) string {
	if e.back != nil {
		return e.back(id)
	}
	return fmt.Sprintf("%s/%d", e.list, id)
}

func recordID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

func (e editor) show(c *web.Ctx) error {
	id, err := recordID(c)
	if err != nil {
		return err
	}
	values, err := e.load(c, id)
	if err != nil {
		return err
	}
	d, err := e.data(c, web.NewForm(values), id)
	if err != nil {
		return err
	}
	return c.Render(e.page, d.Title, d)
}

func (e editor) submit(c *web.Ctx) error {
	id, err := recordID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	saved, err := e.save(c, id, f)
	if err != nil && !f.Absorb(err) {
		return err
	}
	if f.OK() {
		return c.Redirect(e.after(saved), "ok", "Saved.")
	}
	d, err := e.data(c, f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid(e.page, d.Title, d)
}

// invalid is returned by save functions when reading the form already failed.
func invalid(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

// action serves a POST of a small form or a button. A broken rule becomes a
// message on the page the form came from.
func action(fn func(c *web.Ctx, id int64, f *web.Form) (to, message string, err error)) web.Handler {
	return func(c *web.Ctx) error {
		id, err := c.PathID()
		if err != nil {
			return err
		}
		to, message, err := fn(c, id, c.Form())
		if err != nil {
			return err
		}
		return c.Redirect(to, "ok", message)
	}
}

func queryID(c *web.Ctx, name string) int64 {
	id, err := strconv.ParseInt(c.Query(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

// period reads from and to, both dates, defaulting to the last 30 days. end is
// the first moment after the period.
func period(c *web.Ctx) (f *web.Form, from, end time.Time) {
	read := func(name string, fallback time.Time) time.Time {
		t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
		if err != nil {
			return fallback
		}
		return t
	}
	to := read("to", domain.Today())
	from = read("from", to.AddDate(0, 0, -29))
	f = web.NewForm(map[string]string{"from": web.FormatDate(from), "to": web.FormatDate(to)})
	return f, from, to.AddDate(0, 0, 1)
}

// queryForm prefills a filter form from the address.
func queryForm(c *web.Ctx, names ...string) *web.Form {
	v := map[string]string{}
	for _, n := range names {
		v[n] = c.Query(n)
	}
	return web.NewForm(v)
}

// export is the address of a CSV with the filters of the current page.
func export(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func fixed(v float64, digits int) string { return strconv.FormatFloat(v, 'f', digits, 64) }

func path(format string, id int64) string { return fmt.Sprintf(format, id) }

func number(v float64) string {
	if v == 0 {
		return ""
	}
	return web.FormatFloat(v)
}
