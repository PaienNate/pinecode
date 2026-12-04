package main

import (
	"fmt"
	"log"
	"os"

	"github.com/jessevdk/go-flags"

	"auth/api"
	"auth/model"
	"auth/service/attachment"
	"auth/utils"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var opts struct {
		Install   bool `short:"i" long:"install" description:"安装为系统服务"`
		Uninstall bool `long:"uninstall" description:"删除系统服务"`
	}

	_, err := flags.ParseArgs(&opts, os.Args)
	if err != nil {
		return nil
	}

	if opts.Install {
		serviceInstall(true)
		return nil
	}

	if opts.Uninstall {
		serviceInstall(false)
		return nil
	}

	config, err := utils.ReadConfig()
	if err != nil {
		return fmt.Errorf("读取配置失败: %w", err)
	}
	utils.LoggerInit(config.LogFile, "auth", true)
	if err := attachment.InitFileSystem(&attachment.FSConfig{
		TempDir:   "./data/temp",
		UploadDir: "./data/upload",
	}); err != nil {
		return fmt.Errorf("初始化附件文件系统失败: %w", err)
	}

	if err := model.DBInit(config); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	defer model.DBClose()

	return api.Init(config)
}
