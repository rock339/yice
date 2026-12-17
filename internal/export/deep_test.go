package export

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yice/internal/store"
)

func TestExportLargeJSONChecksumMatchesSingleSerialization(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yice.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	raw, _, err := st.EnsureSetupToken(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.SetupOwner(ctx, raw, "owner", "owner@example.com", "password12345")
	if err != nil {
		t.Fatal(err)
	}
	const n = 120
	for i := 0; i < n; i++ {
		if _, err := st.CreateMemo(ctx, u.ID, &store.Memo{ItemCommon: store.ItemCommon{Title: fmt.Sprintf("导出大集合 %d", i), BodyMD: "正文"}}); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	start := time.Now()
	if err := WriteJSON(ctx, st, u.ID, false, &buf); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	var doc ExportDoc
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("export json invalid: %v", err)
	}
	if doc.Manifest.Counts["items"] != n {
		t.Fatalf("items count=%d want %d", doc.Manifest.Counts["items"], n)
	}
	rawOut := buf.Bytes()
	marker := []byte(`,"data":`)
	idx := bytes.Index(rawOut, marker)
	if idx < 0 {
		t.Fatal("missing data marker")
	}
	dataBytes := rawOut[idx+len(marker):]
	if !bytes.HasSuffix(dataBytes, []byte("}\n")) {
		t.Fatalf("unexpected export tail: %q", dataBytes[len(dataBytes)-8:])
	}
	dataBytes = dataBytes[:len(dataBytes)-2]
	if got, want := store.SHA256Hex(dataBytes), doc.Manifest.Checksums["data_sha256"]; got != want {
		t.Fatalf("checksum mismatch: emitted data sha=%s manifest=%s", got, want)
	}
	if !strings.Contains(buf.String(), "导出大集合 119") {
		t.Fatal("large export missing last item")
	}
	t.Logf("exported %d items in %s (%d bytes)", n, elapsed, buf.Len())
}
