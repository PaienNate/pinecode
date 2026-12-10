package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"auth/api/contractimpl"
	"auth/internal/coddyimport"
	"auth/model"
	"auth/utils"
)

func runImportCoddy(args []string) error {
	fs := flag.NewFlagSet("import-coddy", flag.ContinueOnError)
	sourceDir := fs.String("dir", "", "coddy-agent sessions 目录路径（留空则自动探测 /opt/coddy/home/sessions 或 ~/.coddy/sessions）")
	dryRun := fs.Bool("dry-run", false, "仅扫描预览，不写入数据库")
	mode := fs.String("mode", string(coddyimport.ConflictSkip), "已导入会话冲突策略：skip | update | overwrite")
	includeSubagents := fs.Bool("include-subagents", true, "是否一并迁移 subagents/ 子代理会话")
	includeArchived := fs.Bool("include-archived", true, "是否一并迁移已归档会话")
	includeScheduler := fs.Bool("include-scheduler", false, "是否包含定时任务会话")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*sourceDir) == "" && fs.NArg() > 0 {
		*sourceDir = fs.Arg(0)
	}

	config, err := utils.ReadConfig()
	if err != nil {
		return fmt.Errorf("读取配置失败: %w", err)
	}
	if err := model.DBInit(config); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	defer model.DBClose()
	db := model.GetDB()

	scan, err := coddyimport.Scan(db, coddyimport.ScanOptions{
		SourceDir:        *sourceDir,
		IncludeSubagents: *includeSubagents,
		IncludeArchived:  *includeArchived,
		IncludeScheduler: *includeScheduler,
	})
	if err != nil {
		return err
	}
	if scan.SourceDir == "" {
		return errors.New("未探测到 coddy-agent 会话目录，请使用 --dir 指定路径")
	}

	fmt.Printf("Coddy 会话目录: %s\n", scan.SourceDir)
	fmt.Printf("扫描结果: 顶层会话 %d，子代理 %d，消息约 %d，已归档 %d，已跳过定时任务 %d，已导入 %d（可更新 %d），涉及项目 %d 个\n",
		scan.TotalSessions, scan.SubagentSessions, scan.TotalMessages, scan.ArchivedSessions,
		scan.SchedulerSkipped, scan.AlreadyImported, scan.Updatable, len(scan.Projects))
	if *dryRun {
		for _, p := range scan.Projects {
			fmt.Printf("  - %s: %d 会话 (+%d 子代理), %d 消息, 已导入 %d\n",
				p.CWD, p.SessionCount, p.SubagentCount, p.MessageCount, p.AlreadyImported)
		}
		return nil
	}

	conflictMode := coddyimport.ConflictMode(strings.TrimSpace(*mode))
	switch conflictMode {
	case coddyimport.ConflictSkip, coddyimport.ConflictUpdate, coddyimport.ConflictOverwrite:
	default:
		return fmt.Errorf("不支持的 --mode=%q（可选 skip, update, overwrite）", *mode)
	}

	res, err := coddyimport.Import(context.Background(), db, coddyimport.ImportOptions{
		SourceDir:        scan.SourceDir,
		IncludeSubagents: *includeSubagents,
		IncludeArchived:  *includeArchived,
		IncludeScheduler: *includeScheduler,
		Mode:             conflictMode,
		SaveMedia:        contractimpl.StoreMedia,
		OnProgress: func(done, total int, _ string) {
			if done == total || done%50 == 0 {
				fmt.Printf("  进度: %d / %d\n", done, total)
			}
		},
	})
	if err != nil {
		return err
	}

	fmt.Printf("迁移完成: 新增 %d，更新 %d，跳过 %d，失败 %d，写入记录 %d 条，保存图片 %d 张，关联项目 %d 个\n",
		res.Imported, res.Updated, res.Skipped, res.Failed, res.EntriesWritten, res.MediaSaved, res.ProjectsResolved)
	for _, e := range res.Errors {
		fmt.Printf("  [失败] %s (%s): %s\n", e.SourceID, e.Title, e.Error)
	}
	return nil
}
