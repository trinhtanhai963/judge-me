package bridge

import (
	"net"
	"testing"

	"vnoj-refresh/internal/repositories"
)

func TestStatusFromFlags(t *testing.T) {
	tests := []struct {
		name        string
		flags       int
		points      float64
		totalPoints float64
		want        string
	}{
		{"accepted", 0, 10, 10, "AC"},
		{"partial", 0, 5, 10, "PAC"},
		{"wrong answer", 1, 0, 10, "WA"},
		{"runtime error", 2, 0, 10, "RTE"},
		{"time limit", 4, 0, 10, "TLE"},
		{"memory limit", 8, 0, 10, "MLE"},
		{"invalid return", 16, 0, 10, "IR"},
		{"short circuit", 32, 0, 10, "SC"},
		{"output limit", 64, 0, 10, "OLE"},
		// TLE outranks WA when the judge reports both.
		{"tle wins over wa", 4 | 1, 0, 10, "TLE"},
		{"mle wins over rte", 8 | 2, 0, 10, "MLE"},
	}
	for _, tt := range tests {
		if got := StatusFromFlags(tt.flags, tt.points, tt.totalPoints); got != tt.want {
			t.Errorf("%s: StatusFromFlags(%d) = %q, want %q", tt.name, tt.flags, got, tt.want)
		}
	}
}

func TestSeverityOrdering(t *testing.T) {
	// A worse verdict must have a strictly higher index than a better one.
	if severityIndex("AC") >= severityIndex("WA") {
		t.Error("WA should outrank AC")
	}
	if severityIndex("WA") >= severityIndex("TLE") {
		t.Error("TLE should outrank WA")
	}
	if severityIndex("nonexistent") != -1 {
		t.Error("unknown status should return -1")
	}
}

func testCase(caseNum int32, status string, time, memory, points, total float64, batch int32) repositories.SubmissionTestCase {
	tc := repositories.SubmissionTestCase{
		Case:   caseNum,
		Status: status,
		Time:   ptrFloat64(time),
		Memory: ptrFloat64(memory),
		Points: ptrFloat64(points),
		Total:  ptrFloat64(total),
	}
	if batch != 0 {
		tc.Batch = ptrInt32(batch)
	}
	return tc
}

func TestSummarizeNonBatched(t *testing.T) {
	got := summarize([]repositories.SubmissionTestCase{
		testCase(1, "AC", 0.1, 1024, 10, 10, 0),
		testCase(2, "WA", 0.3, 2048, 0, 10, 0),
		testCase(3, "AC", 0.2, 1500, 10, 10, 0),
	})

	if got.Time != 0.3 {
		t.Errorf("Time = %v, want max 0.3", got.Time)
	}
	if got.Memory != 2048 {
		t.Errorf("Memory = %v, want max 2048", got.Memory)
	}
	if round3(got.TotalTime) != 0.6 {
		t.Errorf("TotalTime = %v, want sum 0.6", got.TotalTime)
	}
	if got.CasePoints != 20 || got.CaseTotal != 30 {
		t.Errorf("points = %v/%v, want 20/30", got.CasePoints, got.CaseTotal)
	}
	if got.Result != "WA" {
		t.Errorf("Result = %q, want worst status WA", got.Result)
	}
}

func TestSummarizeBatched(t *testing.T) {
	// A batch scores its minimum points and maximum total, not the sum.
	got := summarize([]repositories.SubmissionTestCase{
		testCase(1, "AC", 0.1, 1000, 10, 10, 1),
		testCase(2, "WA", 0.1, 1000, 0, 10, 1),
		testCase(3, "AC", 0.1, 1000, 10, 10, 2),
		testCase(4, "AC", 0.1, 1000, 10, 10, 2),
		testCase(5, "AC", 0.1, 1000, 5, 5, 0), // standalone case still sums
	})

	// batch 1 -> min(10,0)=0 of max 10; batch 2 -> min(10,10)=10 of max 10; loose -> 5/5.
	if got.CasePoints != 15 {
		t.Errorf("CasePoints = %v, want 15", got.CasePoints)
	}
	if got.CaseTotal != 25 {
		t.Errorf("CaseTotal = %v, want 25", got.CaseTotal)
	}
	if got.Result != "WA" {
		t.Errorf("Result = %q, want WA", got.Result)
	}
}

func TestSummarizeEmpty(t *testing.T) {
	got := summarize(nil)
	if got.CasePoints != 0 || got.CaseTotal != 0 {
		t.Errorf("empty summary should be zero, got %v/%v", got.CasePoints, got.CaseTotal)
	}
	if got.Result != "SC" {
		t.Errorf("Result = %q, want first status code SC", got.Result)
	}
}

func TestPacketRoundtrip(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	sender := NewPacketConn(server)
	receiver := NewPacketConn(client)

	sent := map[string]any{
		"name":          PacketSubmissionRequest,
		"submission-id": float64(42),
		"source":        "print('hello')",
	}
	go func() { _ = sender.Send(sent) }()

	got, err := receiver.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got["name"] != PacketSubmissionRequest {
		t.Errorf("name = %v, want %v", got["name"], PacketSubmissionRequest)
	}
	if got["submission-id"] != float64(42) {
		t.Errorf("submission-id = %v, want 42", got["submission-id"])
	}
	if got["source"] != "print('hello')" {
		t.Errorf("source = %v", got["source"])
	}
}

// TestConcurrentSendFraming is the regression test for the non-atomic write
// bug: interleaved header/payload writes would corrupt the stream.
func TestConcurrentSendFraming(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	sender := NewPacketConn(server)
	receiver := NewPacketConn(client)

	const senders = 8
	for i := 0; i < senders; i++ {
		go func(n int) {
			_ = sender.Send(map[string]any{"name": PacketPing, "seq": n})
		}(i)
	}

	seen := make(map[int]bool)
	for i := 0; i < senders; i++ {
		packet, err := receiver.Receive()
		if err != nil {
			t.Fatalf("Receive %d: %v", i, err)
		}
		if packet["name"] != PacketPing {
			t.Fatalf("corrupted packet: %v", packet)
		}
		seq, ok := packetInt(packet, "seq")
		if !ok {
			t.Fatalf("missing seq: %v", packet)
		}
		if seen[seq] {
			t.Fatalf("duplicate seq %d", seq)
		}
		seen[seq] = true
	}
	if len(seen) != senders {
		t.Errorf("got %d distinct packets, want %d", len(seen), senders)
	}
}

func TestParseProblemList(t *testing.T) {
	// DMOJ sends [[code, mtime], ...]; a plain code list is also accepted.
	pairs := parseProblemList([]any{
		[]any{"aplusb", float64(1700000000)},
		[]any{"fizzbuzz", float64(1700000001)},
	})
	if len(pairs) != 2 {
		t.Fatalf("got %d problems, want 2", len(pairs))
	}
	if _, ok := pairs["aplusb"]; !ok {
		t.Error("aplusb missing")
	}

	flat := parseProblemList([]any{"a", "b"})
	if len(flat) != 2 {
		t.Errorf("got %d problems from flat list, want 2", len(flat))
	}

	if got := parseProblemList("not a list"); len(got) != 0 {
		t.Errorf("malformed input should yield empty set, got %v", got)
	}
}

func TestParseRuntimeVersion(t *testing.T) {
	name, version := parseRuntimeVersion([]any{"python", []any{float64(3), float64(11), float64(2)}})
	if name != "python" || version != "3.11.2" {
		t.Errorf("got (%q, %q), want (python, 3.11.2)", name, version)
	}

	name, version = parseRuntimeVersion([]any{"gcc"})
	if name != "gcc" || version != "" {
		t.Errorf("got (%q, %q), want (gcc, \"\")", name, version)
	}

	if name, _ := parseRuntimeVersion("garbage"); name != "" {
		t.Errorf("malformed entry should yield empty name, got %q", name)
	}
}

func TestClampPriority(t *testing.T) {
	for input, want := range map[int]int{-5: 0, 0: 0, 2: 2, 3: 3, 99: PriorityCount - 1} {
		if got := clampPriority(input); got != want {
			t.Errorf("clampPriority(%d) = %d, want %d", input, got, want)
		}
	}
}

func TestTruncateFeedback(t *testing.T) {
	if got := truncate("short", 50); got != "short" {
		t.Errorf("got %q, want unchanged", got)
	}
	long := make([]byte, 100)
	for i := range long {
		long[i] = 'x'
	}
	if got := truncate(string(long), 50); len(got) != 50 {
		t.Errorf("got length %d, want 50", len(got))
	}
}

func TestInetFromHost(t *testing.T) {
	v4 := inetFromHost("192.168.1.10")
	if !v4.Valid {
		t.Fatal("IPv4 should parse")
	}
	if ones, bits := v4.IPNet.Mask.Size(); ones != 32 || bits != 32 {
		t.Errorf("IPv4 mask = /%d of %d, want /32 of 32", ones, bits)
	}

	v6 := inetFromHost("::1")
	if ones, bits := v6.IPNet.Mask.Size(); ones != 128 || bits != 128 {
		t.Errorf("IPv6 mask = /%d of %d, want /128 of 128", ones, bits)
	}

	if inetFromHost("not-an-ip").Valid {
		t.Error("garbage host should be invalid")
	}
}
