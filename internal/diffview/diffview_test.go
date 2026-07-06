package diffview

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/asriel-dev-apps/specto/internal/ui/styles"
)

const fixedDiff = `diff --git a/a.go b/a.go
index 1111111..2222222 100644
--- a/a.go
+++ b/a.go
@@ -1,3 +1,4 @@
 package main
-func old() {}
+func new() {}
+func added() {}
 
diff --git a/b.txt b/b.txt
index 3333333..4444444 100644
--- a/b.txt
+++ b/b.txt
@@ -1,2 +1,2 @@
-old
+new
 keep
`

func TestParseFixedUnifiedDiff(t *testing.T) {
	doc, stats, err := Parse(fixedDiff)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 2 || stats.Hunks != 2 || stats.Added != 3 || stats.Deleted != 2 {
		t.Fatalf("stats=%+v, want files=2 hunks=2 added=3 deleted=2", stats)
	}
	if len(doc.Files) != 2 || len(doc.Files[0].Hunks) != 1 || len(doc.Files[1].Hunks) != 1 {
		t.Fatalf("unexpected document shape: %+v", doc.Files)
	}
}

func TestRenderTenThousandLineDiffUnderOneSecond(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/big.txt b/big.txt\n")
	b.WriteString("index 1111111..2222222 100644\n")
	b.WriteString("--- a/big.txt\n+++ b/big.txt\n")
	b.WriteString("@@ -1,10000 +1,10000 @@\n")
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&b, "-old %d\n+new %d\n", i, i)
	}
	start := time.Now()
	doc, _, err := Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Render(nil)
	if len(lines) < 10000 {
		t.Fatalf("rendered too few lines: %d", len(lines))
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("render took %s, want <=1s", elapsed)
	}
}

func TestSideBySidePairingGolden(t *testing.T) {
	diff := `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1,6 +1,7 @@
 ctx
-delete only
 mid
-old one
-old two
+new one
+new two
+new three
+add only
 tail
`
	doc, _, err := Parse(diff)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := doc.HunkAt(0)
	if !ok {
		t.Fatal("missing hunk")
	}
	var got [][2]string
	for _, pair := range doc.SideBySidePairs(h) {
		got = append(got, [2]string{pair.Left.Kind + ":" + pair.Left.Text, pair.Right.Kind + ":" + pair.Right.Text})
	}
	want := [][2]string{
		{"context:ctx", "context:ctx"},
		{"delete:delete only", ":"},
		{"context:mid", "context:mid"},
		{"delete:old one", "add:new one"},
		{"delete:old two", "add:new two"},
		{":", "add:new three"},
		{":", "add:add only"},
		{"context:tail", "context:tail"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pairs:\n%#v\nwant:\n%#v", got, want)
	}
}

func TestSideBySideFoldAndGutterMarker(t *testing.T) {
	doc, _, err := Parse(fixedDiff)
	if err != nil {
		t.Fatal(err)
	}
	folded := doc.RenderSideBySide(map[int]bool{0: true}, nil, styles.Dark(), 80)
	if !strings.Contains(strings.Join(folded, "\n"), "folded (1 hunks)") {
		t.Fatalf("fold marker missing:\n%s", strings.Join(folded, "\n"))
	}
	rendered := doc.RenderSideBySide(nil, []Risk{{File: "a.go", LineStart: 2, LineEnd: 2, Severity: "high"}}, styles.Dark(), 80)
	if !strings.Contains(strings.Join(rendered, "\n"), "!") {
		t.Fatalf("risk marker missing:\n%s", strings.Join(rendered, "\n"))
	}
}
