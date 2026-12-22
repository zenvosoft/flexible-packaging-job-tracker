// Command flexible-packaging-job-tracker follows reels of film through
// printing, lamination and slitting until they leave the plant.
package main

import (
	"log"

	"zenvosoft.com/flexible-packaging-job-tracker/internal/domain"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/handlers"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/auth"
	"zenvosoft.com/flexible-packaging-job-tracker/internal/platform/web"
	"zenvosoft.com/flexible-packaging-job-tracker/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Reel Tracker",
		Tagline:   "Follow every job from film to finished reel, and know which film went into which delivery.",
		Accent:    "#7c3aed",
		Port:      8112,
		RoleNames: map[string]string{auth.Operator: "Machine operator", auth.Supervisor: "Production planner"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Scan or find", Path: "/find", Role: auth.Viewer},
			{Label: "Jobs", Path: "/jobs", Role: auth.Viewer},
			{Label: "Runs", Path: "/runs", Role: auth.Viewer},
			{Label: "Reels", Path: "/reels", Role: auth.Viewer},
			{Label: "Receive film", Path: "/receive", Role: auth.Operator},
			{Label: "Deliveries", Path: "/deliveries", Role: auth.Viewer},
			{Label: "Waste and yield", Path: "/reports", Role: auth.Viewer},
			{Label: "Films", Path: "/films", Role: auth.Viewer},
			{Label: "Machines", Path: "/machines", Role: auth.Viewer},
			{Label: "Waste allowances", Path: "/norms", Role: auth.Viewer},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
