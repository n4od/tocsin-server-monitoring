package server_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/auth"
	"github.com/n4od/tocsin-server-monitoring/internal/ingest"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

func gzipJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func post(t *testing.T, url string, body []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out bytes.Buffer
	if _, err := out.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out.Bytes()
}

func ingestBatch(now int64) *ingest.Batch {
	return &ingest.Batch{
		Version: ingest.Version,
		Node: ingest.NodeInfo{
			Hostname: "web-1", OS: "linux", Arch: "amd64", AgentVersion: "dev",
		},
		Samples: []ingest.Sample{{
			TS:            now,
			CPUPercent:    12.5,
			MemTotal:      1000,
			MemUsed:       400,
			UptimeSeconds: 3600,
			Disks: []ingest.Disk{{
				Mount: "/", Total: 1000, Used: 250, Free: 750, UsedPct: 25,
			}},
			Networks: []ingest.Network{{Interface: "eth0", RxBytes: 10, TxBytes: 20, RxBps: 100, TxBps: 200}},
			DiskIOs: []ingest.DiskIO{{
				Device: "vda", ReadBytes: 100, WriteBytes: 200,
				ReadBps: 1000, WriteBps: 2000, ReadIOPS: 2, WriteIOPS: 4,
			}},
		}},
	}
}

func newAgent(t *testing.T, st *store.Store, name string) string {
	t.Helper()
	token, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateNode(context.Background(), name, nil, auth.HashToken(token)); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestIngestAcceptsAuthenticatedGzipBatch(t *testing.T) {
	e := newEnv(t)
	ts, st := e.ts, e.st
	token := newAgent(t, st, "web-1")
	now := time.Now().Unix()

	status, body := post(t, ts.URL+"/api/v1/ingest", gzipJSON(t, ingestBatch(now)), map[string]string{
		"Authorization":    "Bearer " + token,
		"Content-Type":     "application/json",
		"Content-Encoding": "gzip",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	var resp struct {
		Inserted  int `json:"inserted"`
		Duplicate int `json:"duplicate"`
		Rejected  int `json:"rejected"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Inserted != 1 || resp.Duplicate != 0 || resp.Rejected != 0 {
		t.Fatalf("resp = %+v", resp)
	}

	// Replaying the same batch is idempotent.
	status, body = post(t, ts.URL+"/api/v1/ingest", gzipJSON(t, ingestBatch(now)), map[string]string{
		"Authorization":    "Bearer " + token,
		"Content-Encoding": "gzip",
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Duplicate != 1 {
		t.Fatalf("duplicate = %d, want 1", resp.Duplicate)
	}
}

func TestIngestStatusAndHistoryEndpoints(t *testing.T) {
	e := newEnv(t)
	ts, st := e.ts, e.st
	token := newAgent(t, st, "web-1")
	now := time.Now().Unix()

	if status, body := post(t, ts.URL+"/api/v1/ingest", gzipJSON(t, ingestBatch(now)), map[string]string{
		"Authorization":    "Bearer " + token,
		"Content-Encoding": "gzip",
	}); status != http.StatusOK {
		t.Fatalf("ingest status = %d, body = %s", status, body)
	}

	status, _, body := e.get(t, "/api/v1/nodes")
	if status != http.StatusOK {
		t.Fatalf("nodes status = %d", status)
	}
	var list struct {
		Nodes []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Latest *struct {
				CPU float64 `json:"cpu_pct"`
			} `json:"latest"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Nodes) != 1 || list.Nodes[0].Name != "web-1" {
		t.Fatalf("nodes = %+v", list.Nodes)
	}
	if list.Nodes[0].Status != store.NodeOnline {
		t.Fatalf("status = %q", list.Nodes[0].Status)
	}
	if list.Nodes[0].Latest == nil || list.Nodes[0].Latest.CPU != 12.5 {
		t.Fatalf("latest = %+v", list.Nodes[0].Latest)
	}

	url := "/api/v1/nodes/web-1/series?from=" +
		strconv.FormatInt(now-60, 10) + "&to=" + strconv.FormatInt(now+60, 10) + "&resolution=raw"
	status, _, body = e.get(t, url)
	if status != http.StatusOK {
		t.Fatalf("series status = %d, body = %s", status, body)
	}
	var series struct {
		Points []struct {
			CPU float64 `json:"cpu_pct"`
		} `json:"points"`
		Disks []struct {
			Mount string `json:"mount"`
		} `json:"disks"`
		Networks []struct {
			Interface string `json:"interface"`
			Points    []struct {
				RxBps float64 `json:"rx_bps"`
			} `json:"points"`
		} `json:"networks"`
		DiskIO []struct {
			Device string `json:"device"`
			Points []struct {
				ReadBps float64 `json:"read_bps"`
			} `json:"points"`
		} `json:"disk_io"`
	}
	if err := json.Unmarshal(body, &series); err != nil {
		t.Fatal(err)
	}
	if len(series.Points) != 1 || series.Points[0].CPU != 12.5 {
		t.Fatalf("points = %+v", series.Points)
	}
	if len(series.Disks) != 1 || series.Disks[0].Mount != "/" {
		t.Fatalf("disks = %+v", series.Disks)
	}
	if len(series.Networks) != 1 || len(series.Networks[0].Points) != 1 ||
		series.Networks[0].Points[0].RxBps != 100 {
		t.Fatalf("networks = %+v", series.Networks)
	}
	if len(series.DiskIO) != 1 || len(series.DiskIO[0].Points) != 1 ||
		series.DiskIO[0].Points[0].ReadBps != 1000 {
		t.Fatalf("disk_io = %+v", series.DiskIO)
	}
}

func TestIngestRejectsBadAuthAndEncoding(t *testing.T) {
	e := newEnv(t)
	ts, st := e.ts, e.st
	token := newAgent(t, st, "web-1")
	now := time.Now().Unix()
	body := gzipJSON(t, ingestBatch(now))

	cases := []struct {
		name    string
		body    []byte
		headers map[string]string
		want    int
	}{
		{
			name:    "missing token",
			body:    body,
			headers: map[string]string{},
			want:    http.StatusUnauthorized,
		},
		{
			name:    "malformed token",
			body:    body,
			headers: map[string]string{"Authorization": "Bearer nope"},
			want:    http.StatusUnauthorized,
		},
		{
			name:    "unknown token",
			body:    body,
			headers: map[string]string{"Authorization": "Bearer tok_" + repeatA(43)},
			want:    http.StatusUnauthorized,
		},
		{
			name: "unsupported encoding",
			body: body,
			headers: map[string]string{
				"Authorization":    "Bearer " + token,
				"Content-Encoding": "br",
			},
			want: http.StatusUnsupportedMediaType,
		},
		{
			name: "invalid gzip",
			body: []byte("definitely not gzip"),
			headers: map[string]string{
				"Authorization":    "Bearer " + token,
				"Content-Encoding": "gzip",
			},
			want: http.StatusBadRequest,
		},
		{
			name: "invalid json",
			body: []byte("{"),
			headers: map[string]string{
				"Authorization": "Bearer " + token,
			},
			want: http.StatusBadRequest,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, resp := post(t, ts.URL+"/api/v1/ingest", c.body, c.headers)
			if status != c.want {
				t.Fatalf("status = %d, want %d, body = %s", status, c.want, resp)
			}
		})
	}
}

func TestIngestTwoNodesAreIsolated(t *testing.T) {
	e := newEnv(t)
	ts, st := e.ts, e.st
	tokenA := newAgent(t, st, "web-1")
	tokenB := newAgent(t, st, "db-1")
	now := time.Now().Unix()

	batchA := ingestBatch(now)
	batchA.Samples[0].CPUPercent = 10
	batchB := ingestBatch(now)
	batchB.Samples[0].CPUPercent = 90

	for _, item := range []struct {
		token string
		batch *ingest.Batch
	}{{tokenA, batchA}, {tokenB, batchB}} {
		status, body := post(t, ts.URL+"/api/v1/ingest", gzipJSON(t, item.batch), map[string]string{
			"Authorization":    "Bearer " + item.token,
			"Content-Encoding": "gzip",
		})
		if status != http.StatusOK {
			t.Fatalf("status = %d, body = %s", status, body)
		}
	}

	for name, want := range map[string]float64{"web-1": 10, "db-1": 90} {
		url := "/api/v1/nodes/" + name + "/series?from=" +
			strconv.FormatInt(now-60, 10) + "&to=" + strconv.FormatInt(now+60, 10)
		status, _, body := e.get(t, url)
		if status != http.StatusOK {
			t.Fatalf("%s series status = %d, body = %s", name, status, body)
		}
		var series struct {
			Points []struct {
				CPU float64 `json:"cpu_pct"`
			} `json:"points"`
		}
		if err := json.Unmarshal(body, &series); err != nil {
			t.Fatal(err)
		}
		if len(series.Points) != 1 || series.Points[0].CPU != want {
			t.Fatalf("%s points = %+v, want cpu %v", name, series.Points, want)
		}
	}
}

func TestIngestRejectsDisabledNode(t *testing.T) {
	e := newEnv(t)
	ts, st := e.ts, e.st
	token := newAgent(t, st, "web-1")
	node, err := st.NodeByName(context.Background(), "web-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE nodes SET status = ? WHERE id = ?`, store.NodeDisabled, node.ID); err != nil {
		t.Fatal(err)
	}

	status, body := post(t, ts.URL+"/api/v1/ingest", gzipJSON(t, ingestBatch(time.Now().Unix())), map[string]string{
		"Authorization": "Bearer " + token,
	})
	if status != http.StatusForbidden {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

func repeatA(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
