package main

import (
	"errors"
	"flag"
	"path/filepath"

	"auth/internal/platform"
	"auth/internal/servetray"
)

func runTrayOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	instance := fs.String("instance", "", "PineCode tray state directory")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if !filepath.IsAbs(*instance) || fs.NArg() != 1 {
		return errors.New("usage: pinecode open --instance <absolute state directory> <folder>")
	}
	target, err := servetray.OpenProject(*instance, fs.Arg(0))
	if err == nil {
		err = platform.OpenBrowser(target)
	}
	if err != nil {
		servetray.ShowOpenError(err)
	}
	return err
}
