package main

import (
	"log"

	"github.com/textend-dev/editor/internal/app"
)

func main() {
	if err := app.New().Run(); err != nil {
		log.Fatal(err)
	}
}
