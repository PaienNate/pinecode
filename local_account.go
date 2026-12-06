package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"golang.org/x/term"

	"auth/model"
	"auth/service/user"
	"auth/utils"
)

func logInstancePaths(config *utils.AppConfig) {
	cwd, err := os.Getwd()
	if err != nil {
		log.Printf("无法识别工作目录: %v", err)
		return
	}
	log.Printf("配置: %s；数据库: %s；默认工作区: %s", filepath.Join(cwd, "data", "config.yaml"), model.DatabaseLocation(config.DSN), cwd)
}

func runLocalAccount(args []string) error {
	if len(args) != 2 || args[0] != "create-admin" {
		return errors.New("用法: pinecode user create-admin <用户名>")
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("创建管理员需要交互式终端")
	}
	fmt.Fprint(os.Stderr, "管理员密码: ")
	password, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return fmt.Errorf("读取密码: %w", err)
	}
	defer clear(password)
	if len(password) < 8 || len(password) > 100 {
		return errors.New("密码长度需要 8 到 100 字节")
	}
	fmt.Fprint(os.Stderr, "确认密码: ")
	confirmation, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return fmt.Errorf("读取确认密码: %w", err)
	}
	defer clear(confirmation)
	if !bytes.Equal(password, confirmation) {
		return errors.New("两次输入的密码不一致")
	}
	cfg, err := utils.ReadConfig()
	if err != nil {
		return fmt.Errorf("读取配置: %w", err)
	}
	logInstancePaths(cfg)
	if err := model.DBInit(cfg); err != nil {
		return fmt.Errorf("初始化数据库: %w", err)
	}
	defer model.DBClose()
	u, err := user.UserCreateAdmin(args[1], string(password))
	if err != nil {
		return fmt.Errorf("创建管理员: %w", err)
	}
	fmt.Printf("已创建管理员 %s\n", u.Username)
	return nil
}
