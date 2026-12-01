package main

import (
	"os"

	"dm/internal/dungeon"
)

func main() {
	os.Exit(dungeon.Run(os.Args[1:]))
}
