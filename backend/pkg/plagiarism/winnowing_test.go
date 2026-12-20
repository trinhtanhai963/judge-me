package plagiarism

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestWinnowingDetectsRenamedVariablesAndIgnoresUnrelated(t *testing.T) {
	srcA := `
// solve sum
int main() {
    int n, total = 0;
    for (int i = 0; i < n; i++) {
        int val;
        if (val > 0) {
            total += val;
        }
    }
    return 0;
}
`
	srcB := `
int main(){int count,sum=0;/*different comment*/for(int idx=0;idx<count;idx++){int x;if(x>0){sum+=x;}}return 0;}
`
	srcC := `
def fib(k):
    if k <= 1: return k
    a, b = 0, 1
    while k > 1:
        a, b = b, a + b
        k -= 1
    return b
`
	docs := []SubmissionDoc{
		{SubmissionID: 1, UserID: 10, Username: "alice", Language: "CPP17", Source: srcA},
		{SubmissionID: 2, UserID: 20, Username: "bob", Language: "CPP17", Source: srcB},
		{SubmissionID: 3, UserID: 30, Username: "carol", Language: "PY3", Source: srcC},
	}

	opts := DefaultOptions()
	opts.MinSimilarity = 0.2
	matches := Compare(docs, opts)
	if len(matches) == 0 {
		t.Fatal("expected alice & bob to match after identifier normalization")
	}
	top := matches[0]
	if !(top.UserA == "alice" && top.UserB == "bob") && !(top.UserA == "bob" && top.UserB == "alice") {
		t.Fatalf("unexpected top match: %+v", top)
	}
	if top.Similarity < 0.8 {
		t.Errorf("expected similarity >= 0.8 for renamed copy, got %.3f", top.Similarity)
	}
	if top.LineAStart <= 0 || top.LineAEnd < top.LineAStart {
		t.Errorf("invalid LineA range: %d..%d", top.LineAStart, top.LineAEnd)
	}
	if top.LineBStart <= 0 || top.LineBEnd < top.LineBStart {
		t.Errorf("invalid LineB range: %d..%d", top.LineBStart, top.LineBEnd)
	}
	for _, m := range matches {
		if m.UserA == "carol" || m.UserB == "carol" {
			if m.Similarity >= 0.3 {
				t.Errorf("unrelated solution matched too high: %+v", m)
			}
		}
	}
}

func TestWinnowingLineRangesAndWorkerDeterminism(t *testing.T) {
	shared := `
for (int i = 0; i < n; i++) {
    if (a[i] > best) {
        best = a[i];
    }
}
`
	docs := []SubmissionDoc{
		{SubmissionID: 10, UserID: 1, Username: "u1", Language: "CPP20", Source: "// header\n// pad\n" + shared + "\nreturn 0;\n"},
		{SubmissionID: 11, UserID: 2, Username: "u2", Language: "CPP20", Source: "// a\n// b\n// c\n// d\n// e\n" + shared + "\nreturn 1;\n"},
		// Same user as u1 — must be ignored.
		{SubmissionID: 12, UserID: 1, Username: "u1", Language: "CPP20", Source: shared},
	}

	o1 := DefaultOptions()
	o1.Workers = 1
	o1.MinSimilarity = 0.2
	r1 := Compare(docs, o1)

	o4 := DefaultOptions()
	o4.Workers = 4
	o4.MinSimilarity = 0.2
	r4 := Compare(docs, o4)

	if len(r1) != 2 || len(r4) != 2 {
		t.Fatalf("expected exactly 2 cross-user matches ((10,11) and (11,12)), got r1=%d r4=%d", len(r1), len(r4))
	}
	var match1011 *MatchPair
	for i := range r1 {
		if r1[i] != r4[i] {
			t.Fatalf("non-deterministic worker pool output at %d: r1=%+v r4=%+v", i, r1[i], r4[i])
		}
		if (r1[i].SubA == 10 && r1[i].SubB == 11) || (r1[i].SubA == 11 && r1[i].SubB == 10) {
			match1011 = &r1[i]
		}
		if (r1[i].SubA == 10 && r1[i].SubB == 12) || (r1[i].SubA == 12 && r1[i].SubB == 10) {
			t.Fatalf("same-user pair (10,12) must be ignored: %+v", r1[i])
		}
	}
	if match1011 == nil {
		t.Fatalf("missing expected match (10,11) in %+v", r1)
	}
	// Shared block starts on line 4 in doc 10 and line 7 in doc 11 (exact +3 line offset).
	if match1011.LineAStart != 4 || match1011.LineAEnd < 8 || match1011.LineAEnd > 10 {
		t.Errorf("unexpected LineA range: %d..%d", match1011.LineAStart, match1011.LineAEnd)
	}
	if match1011.LineBStart != 7 || match1011.LineBEnd < 11 || match1011.LineBEnd > 13 {
		t.Errorf("unexpected LineB range: %d..%d", match1011.LineBStart, match1011.LineBEnd)
	}
	if match1011.LineBStart-match1011.LineAStart != 3 {
		t.Errorf("expected exact 3-line offset, got LineAStart=%d LineBStart=%d", match1011.LineAStart, match1011.LineBStart)
	}
}

func TestMOSSDisabledAndConsentRequired(t *testing.T) {
	docs := []SubmissionDoc{{SubmissionID: 1, UserID: 1, Username: "alice", Source: "int main(){}"}}

	if _, err := SubmitMOSS(context.Background(), MOSSConfig{}, true, "CPP17", docs); !errors.Is(err, ErrMOSSDisabled) {
		t.Fatalf("expected ErrMOSSDisabled, got %v", err)
	}
	if _, err := SubmitMOSS(context.Background(), MOSSConfig{Enabled: true, UserID: "123"}, true, "CPP17", docs); !errors.Is(err, ErrMOSSConsentRequired) {
		t.Fatalf("expected ErrMOSSConsentRequired when config flag false, got %v", err)
	}
	if _, err := SubmitMOSS(context.Background(), MOSSConfig{Enabled: true, AllowExternalMOSS: true, UserID: "123"}, false, "CPP17", docs); !errors.Is(err, ErrMOSSConsentRequired) {
		t.Fatalf("expected ErrMOSSConsentRequired when request consent false, got %v", err)
	}
	if _, err := SubmitMOSS(context.Background(), MOSSConfig{Enabled: true, AllowExternalMOSS: true}, true, "CPP17", docs); !errors.Is(err, ErrMOSSNotConfigured) {
		t.Fatalf("expected ErrMOSSNotConfigured without UserID, got %v", err)
	}
}

func TestMOSSProtocolWithMockPipe(t *testing.T) {
	docs := []SubmissionDoc{
		{SubmissionID: 1, UserID: 1, Username: "alice", Source: "int main(){return 0;}"},
		{SubmissionID: 2, UserID: 2, Username: "bob", Source: "int main(){return 0;}"},
	}

	client, server := net.Pipe()
	defer server.Close()

	var captured strings.Builder
	done := make(chan struct{})
	go func() {
		defer close(done)
		r := bufio.NewReader(server)
		for i := 0; i < 6; i++ {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			captured.WriteString(line)
		}
		_, _ = server.Write([]byte("yes\n"))
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			captured.WriteString(line)
			if strings.HasPrefix(line, "file ") {
				parts := strings.Fields(line)
				if len(parts) >= 4 {
					sz, _ := strconv.Atoi(parts[3])
					if sz > 0 {
						buf := make([]byte, sz)
						if _, err := io.ReadFull(r, buf); err != nil {
							return
						}
						captured.Write(buf)
					}
				}
				continue
			}
			if strings.HasPrefix(line, "query ") {
				_, _ = server.Write([]byte("http://moss.example/results/1/999\n"))
				_, _ = r.ReadString('\n') // consume "end\n"
				return
			}
		}
	}()

	cfg := MOSSConfig{
		Enabled:           true,
		AllowExternalMOSS: true,
		UserID:            "424242",
		Comment:           "test contest",
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return client, nil
		},
	}

	res, err := SubmitMOSS(context.Background(), cfg, true, "CPP20", docs)
	if err != nil {
		t.Fatalf("SubmitMOSS error: %v", err)
	}
	<-done

	if res.ReportURL != "http://moss.example/results/1/999" || res.FilesUploaded != 2 || res.Language != "cc" {
		t.Fatalf("unexpected MOSS result: %+v", res)
	}
	if !strings.Contains(captured.String(), "moss 424242") || !strings.Contains(captured.String(), "file 1 cc ") {
		t.Fatalf("unexpected MOSS protocol transcript:\n%s", captured.String())
	}
}
