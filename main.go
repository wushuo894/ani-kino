package main

import (
	_ "embed"
	"log"

	"github.com/wushuo894/ani-kino/internal/app"
)

//go:embed resources/icon.png
var appIconPNG []byte

func main() {
	if err := app.Run(appIconPNG); err != nil {
		log.Fatal(err)
	}
}
