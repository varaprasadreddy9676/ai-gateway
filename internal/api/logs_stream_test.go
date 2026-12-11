package api

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLogStreamDeliversNewRecords(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ts, admin := testServerWithModelGW(t, &fakeModelBackend{})
	if _, err := apiTestStore.DB.Exec(context.Background(), `DELETE FROM log_events`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/admin/v1/logs/stream?service=stream-test", nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	// Consume the connected comment, then insert a row the stream should pick up.
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("first line=%q err=%v", line, err)
	}
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO log_events(level,service,message) VALUES('warn','stream-test','live-log')`); err != nil {
		t.Fatal(err)
	}
	var event, data string
	for i := 0; i < 20 && (event == "" || data == ""); i++ {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	if event != "log" || !strings.Contains(data, "live-log") {
		t.Fatalf("event=%q data=%q", event, data)
	}
}
