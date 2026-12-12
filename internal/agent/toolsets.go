package agent

// 两组工具面在这里锁死：不进配置，改它必须改代码、必须过 toolsets_test.go
// 的逐项断言。
//
// 为什么不做成配置项：工具面一旦可配，就等于把"领导班子没有直接写文件的
// 工具"这条身份约束交给了默认值、继承链和某次配置合并。而它坏掉的那天
// 不会报错——一把手会安静地开始自己动手，那正是这套设计要防的事。

// leaderTools 是一把手能看到的全部工具，顺序即提示词里的顺序。
//
// 直接写文件的工具一个都不给：write、edit、apply_patch、mkdir、mv、rm、
// rmdir、touch。这不是"默认关掉"，而是候选里没有——它想改文件，唯一的
// 路是把活派出去。
//
// shell 故意留着。shell 本来就能写文件，假装拦得住只会让约束变成一句谎；
// 要拦的是更常见的那件事：顺手把活干了。所以它的用途写在角色提示词里，
// 限定为"紧急时自己上手"的三档具体情形，而不是一句"尽量少用"。
var leaderTools = []string{
	"read", "glob", "grep", "list", "skill", "webfetch", "websearch", "todowrite", "question", "propose", "shell", "job", "subagent", "canvas_inspect",
}

// staffTools 是一次性成员的工具面：能读、能写、能跑。
//
// 三样故意不在里面：
//   - subagent：一个人只能被派一次活，成员不许再派活（防递归）。
//   - question：成员无人值守，问了没人答，只会把父回合挂住。
//   - todowrite：计划面板是一把手的东西，成员没有计划可写。
var staffTools = []string{
	"read", "glob", "grep", "list",
	"write", "edit", "apply_patch", "mkdir", "mv", "rm", "rmdir", "touch",
	"shell", "job", "skill", "webfetch", "canvas_show", "canvas_inspect",
}

// LeaderTools returns the leadership tool face.
//
// It is a copy: the face is a constant, so a caller that sorts or filters what
// it receives must not be able to rewrite it for the next session.
func LeaderTools() []string { return append([]string(nil), leaderTools...) }

// StaffTools returns the worker tool face, as a copy for the same reason.
func StaffTools() []string { return append([]string(nil), staffTools...) }
