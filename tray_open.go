package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"

	yamlv3 "gopkg.in/yaml.v3"

	"auth/internal/host/desktop"
	"auth/internal/host/servetray"
	"auth/utils"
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
		dataDir := filepath.Dir(*instance)
		desktopCfg := loadDesktopConfigForDataDir(dataDir)
		err = desktop.OpenURL(target, desktopCfg.Enabled, desktopCfg.Browser, filepath.Join(dataDir, "desktop"))
	}
	if err != nil {
		servetray.ShowOpenError(err)
	}
	return err
}

func loadDesktopConfigForDataDir(dataDir string) utils.DesktopConfig {
	raw, err := os.ReadFile(filepath.Join(dataDir, "config.yaml")) // #nosec G304 -- derived from PineCode's own tray instance directory
	if err != nil {
		return utils.DesktopConfig{}
	}
	var parsed struct {
		Desktop utils.DesktopConfig `yaml:"desktop"`
	}
	if err := yamlv3.Unmarshal(raw, &parsed); err != nil {
		return utils.DesktopConfig{}
	}
	return parsed.Desktop
}
