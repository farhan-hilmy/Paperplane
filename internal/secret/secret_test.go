package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestNeverPrints(t *testing.T) {
	s := New("hunter2-token")
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "token", s, "cfg", struct{ T String }{s})
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "token", s)
	fmt.Fprintf(&buf, "%v %+v %#v %s %q", s, s, s, s, s)
	j, _ := json.Marshal(struct{ T String }{s})
	buf.Write(j)
	if strings.Contains(buf.String(), "hunter2") {
		t.Fatalf("secret leaked: %s", buf.String())
	}
	if s.Reveal() != "hunter2-token" {
		t.Fatal("Reveal lost the value")
	}
}
