package daemon

import (
	"slices"
	"strings"
	"testing"
)

func TestCatalogNews(t *testing.T) {
	titles := map[string]string{"deepwiki": "DeepWiki", "github": "GitHub"}
	before := seenTools{"github": {"get_issue"}}
	now := seenTools{"deepwiki": {"read_wiki_contents", "read_wiki_structure"}, "github": {"get_issue"}}
	got := catalogNews(before, now, titles)
	if len(got) != 1 || !strings.Contains(got[0].text, "DeepWiki (read_wiki_contents, read_wiki_structure)") || got[0].server != "deepwiki" {
		t.Fatalf("added server: %v", got)
	}
	if got := catalogNews(now, now, titles); len(got) != 0 {
		t.Fatalf("nothing changed, nothing to say: %v", got)
	}
	got = catalogNews(now, seenTools{"github": {"get_issue", "list_issues"}}, titles)
	if len(got) != 2 || !slices.ContainsFunc(got, func(n news) bool { return strings.Contains(n.text, "GitHub (list_issues)") }) ||
		!slices.ContainsFunc(got, func(n news) bool { return strings.Contains(n.text, "no longer have deepwiki") }) {
		t.Fatalf("new tool and removed server: %v", got)
	}
}
