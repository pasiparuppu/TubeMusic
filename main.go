package main

import (
	"log"

	"github.com/egoist/mygo"

	"bitchord/internal/app"
)

func main() {
	// The name mygo.config.ts gives, for builds that don't go through mygo
	// build or mygo dev, which would take the executable's: the windows'
	// titles, the tray's tooltip and where the app keeps its data.
	mygo.App.SetName("TubeMusic")
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
