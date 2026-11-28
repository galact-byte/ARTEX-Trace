package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Autumn-27/artex/internal/windowsbuild"
)

func main() {
	root, err := os.Getwd()
	if err == nil {
		err = windowsbuild.Execute(context.Background(), root, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
