package skills

import "testing"

func skillsNamed(names ...string) []Skill {
	out := make([]Skill, 0, len(names))
	for _, name := range names {
		out = append(out, Skill{Name: name})
	}
	return out
}

func skillNames(list []Skill) []string {
	out := make([]string, 0, len(list))
	for _, skill := range list {
		out = append(out, skill.Name)
	}
	return out
}

// 知悉范围是权限语义：没说能用的，就是不能用。这一点和工具面的
// "nil = 全量"相反，所以单独钉死。
func TestOnlyKeepsJustTheNamedSkills(t *testing.T) {
	all := skillsNamed("rpa-feat", "vue-best-practices", "crossreview")

	got := skillNames(Only(all, []string{"vue-best-practices"}))
	if len(got) != 1 || got[0] != "vue-best-practices" {
		t.Fatalf("Only kept %v", got)
	}
}

func TestOnlyWithNoNamesYieldsNothing(t *testing.T) {
	all := skillsNamed("rpa-feat")

	if got := Only(all, nil); got != nil {
		t.Fatalf("an empty clearance offered %v", skillNames(got))
	}
	if got := Only(all, []string{"  "}); got != nil {
		t.Fatalf("a blank clearance offered %v", skillNames(got))
	}
}

func TestOnlyIgnoresNamesTheCatalogDoesNotHave(t *testing.T) {
	all := skillsNamed("rpa-feat")

	got := Only(all, []string{"rpa-feat", "not-installed"})
	if len(got) != 1 || got[0].Name != "rpa-feat" {
		t.Fatalf("Only kept %v", skillNames(got))
	}
}

// 名字有空白时按去掉空白后的名字比较，配置里多打一个空格不该让技能消失。
func TestOnlyTrimsConfiguredNames(t *testing.T) {
	all := skillsNamed("rpa-feat")

	got := Only(all, []string{" rpa-feat "})
	if len(got) != 1 {
		t.Fatalf("a padded name was not matched: %v", skillNames(got))
	}
}
