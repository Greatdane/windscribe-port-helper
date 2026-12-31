package windscribe

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRenewPort(t *testing.T) {
	port, failPost := 1000, true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		epf := "false"
		switch r.Method {
		case http.MethodDelete:
			port, epf = 0, "true"
		case http.MethodPost:
			if failPost {
				fmt.Fprint(w, `{"errorCode":1,"errorMessage":"busy"}`)
				return
			}
			port = 2000
		}
		if port != 0 {
			epf = fmt.Sprintf(`{"ext":"%d","int":%d,"start_ts":100}`, port, port)
		}
		fmt.Fprintf(w, `{"data":{"success":1,"epf":%s}}`, epf)
	}))
	defer srv.Close()
	c := New("hash")
	c.url = srv.URL

	if _, err := c.RenewPort(); err == nil || port != 0 {
		t.Fatalf("err %v, port %d", err, port)
	}
	failPost = false
	p, err := c.RenewPort()
	if err != nil || p.Port != 2000 || p.Expires.Unix() != 100+expiryExtension {
		t.Fatalf("port %+v, err %v", p, err)
	}
}
