package webos

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestClosedDeveloperPortFails(t *testing.T) {
	r := Test(t.Context(), "127.0.0.9", "io.app", "", time.Millisecond)
	if r.Pass || len(r.Facts) != 1 || r.Facts[0].ID != "developer_mode" || r.Facts[0].State != "FAIL" {
		t.Fatalf("%+v", r)
	}
}

func TestConsumerRateCountsOnlyTheTV(t *testing.T) {
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := sent.Add(100000)
		fmt.Fprintf(w, `{"consumers":[{"remote_addr":"192.168.0.146:5000","send":%d},{"remote_addr":"192.168.0.9:1","send":999999}]}`, n)
	}))
	defer srv.Close()
	Go2RTC = srv.URL
	rate, found, err := consumerRate(t.Context(), "pip", "192.168.0.146", 100*time.Millisecond)
	if err != nil || !found || rate != 1000000 {
		t.Fatalf("rate %d found %v err %v", rate, found, err)
	}
	if _, found, _ := consumerRate(t.Context(), "pip", "192.168.0.50", time.Millisecond); found {
		t.Fatal("foreign consumer counted")
	}
}
