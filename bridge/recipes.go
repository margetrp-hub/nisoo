package main

// BridgeRecipe defines a reusable multi-step recipe skeleton inspired by Goose Recipes.
// Runners are NEVER hardcoded or defaulted silently — callers must bind explicit runners per step.
type BridgeRecipe struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	StepSlots   []string `json:"stepSlots"`
	Example     string   `json:"example"`
}

func ListBridgeRecipes() []BridgeRecipe {
	return []BridgeRecipe{
		{
			ID:          "implement-and-review",
			Name:        "编码实现 + 异构引擎交叉 Review",
			Description: "先由引擎 A 在隔离 worktree 修改并跑测，再由引擎 B 对同一分支进行只读审查并汇报改动结论。",
			StepSlots:   []string{"step1: implement (edit)", "step2: review (readonly)"},
			Example:     "让 codex 实现接口补全单测，然后让 agy 对分支做只读代码审查",
		},
		{
			ID:          "plan-then-implement",
			Name:        "架构规划 → 实操编码",
			Description: "先让引擎 A 输出可执行方案与边界约束，再由引擎 B 按方案落地修改。",
			StepSlots:   []string{"step1: plan (plan)", "step2: execute (edit)"},
			Example:     "让 claude 先规划并发重构方案，再由 codex 在隔离分支改写",
		},
		{
			ID:          "readonly-dual-audit",
			Name:        "双引擎只读安全与性能会诊",
			Description: "对同一仓库进行只读巡检与二次交叉核验，零工作区写入风险。",
			StepSlots:   []string{"step1: primary_audit (readonly)", "step2: second_opinion (readonly)"},
			Example:     "让 agy 排查 SQLite 锁竞争，再让 claude 做二次独立审计",
		},
	}
}
