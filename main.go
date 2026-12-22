// Command edible-oil-refinery-tracker follows crude oil from the weighbridge
// through tanks and refining stages into packs, and shows what was lost.
package main

import (
	"log"

	"zenvosoft.com/edible-oil-refinery-tracker/internal/domain"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/handlers"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/auth"
	"zenvosoft.com/edible-oil-refinery-tracker/internal/platform/web"
	"zenvosoft.com/edible-oil-refinery-tracker/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Edible Oil Refinery Tracker",
		Tagline: "Follow crude intake, losses and packed output",
		Accent:  "#8a5a00",
		Port:    8079,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Plant operator",
			auth.Supervisor: "Production manager",
		},
		Nav: []web.NavItem{
			{Label: "Plant today", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Crude intake", Path: "/deliveries", Role: auth.Viewer},
			{Label: "Tanks", Path: "/tanks", Role: auth.Viewer},
			{Label: "Refining batches", Path: "/batches", Role: auth.Viewer},
			{Label: "Packing", Path: "/runs", Role: auth.Viewer},
			{Label: "Losses", Path: "/losses", Role: auth.Viewer},
			{Label: "Material balance", Path: "/balance", Role: auth.Viewer},
			{Label: "Import weights", Path: "/import", Role: auth.Operator},
			{Label: "Oils", Path: "/oils", Role: auth.Viewer},
			{Label: "Suppliers", Path: "/suppliers", Role: auth.Viewer},
			{Label: "Refining routes", Path: "/routes", Role: auth.Viewer},
			{Label: "Packs", Path: "/packs", Role: auth.Viewer},
			{Label: "Plant rules", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
