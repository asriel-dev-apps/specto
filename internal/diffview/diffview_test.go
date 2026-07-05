package diffview

import (
	"fmt"
	"strings"
	"testing"
	"time"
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
