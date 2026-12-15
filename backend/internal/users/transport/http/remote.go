package transport

import (
	"net"
	"net/http"
	"strings"
)

func (s *Handler) remoteKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.trusted != nil && s.trusted.Contains(net.ParseIP(host)) {
		chain := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		for i := len(chain) - 1; i >= 0; i-- {
			v := net.ParseIP(strings.TrimSpace(chain[i]))
			if v == nil {
				break
			}

			host = v.String()
			if !s.trusted.Contains(v) {
				break
			}
		}
	}

	return "ip:" + host
}
