package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kardianos/service"
)

type program struct{}

func (p *program) Start(s service.Service) error {
	// Start should not block. Do the actual work async.
	go p.run()
	return nil
}

func (p *program) run() {
	// Do work here
	main()
}

func (p *program) Stop(s service.Service) error {
	// Stop should not block. Return with a few seconds.
	return nil
}

func serviceInstall(isInstall bool) {
	cwd, _ := os.Getwd()
	wd, _ := filepath.Abs(cwd)

	svcConfig := &service.Config{
		Name:             "pinecode",
		DisplayName:      "PineCode",
		Description:      "PineCode Web Coding Agent Service",
		WorkingDirectory: wd,
	}

	prg := &program{}
	fmt.Println("正在试图访问系统服务 ...")
	s, err := service.New(prg, svcConfig)
	if err != nil {
		fmt.Printf("初始化系统服务失败: %s\n", err.Error())
		return
	}

	if isInstall {
		fmt.Println("正在安装系统服务，安装完成后，PineCode 将自动随系统启动")
		_, err = s.Logger(nil)
		if err != nil {
			fmt.Printf("初始化服务日志失败: %s\n", err.Error())
		}
		err = s.Install()
		if err != nil {
			fmt.Printf("安装失败: %s\n", err.Error())
			return
		}

		fmt.Println("安装完成，正在启动……")
		_ = s.Start()
	} else {
		fmt.Println("正在卸载系统服务……")
		_ = s.Stop()
		_ = s.Uninstall()
		fmt.Println("系统服务已删除")
	}
}
