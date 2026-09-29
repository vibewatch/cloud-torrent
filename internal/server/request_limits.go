package server

import (
	"errors"
	"log"
	"net/http"
	"time"
)

func withRequestBodyDeadline(next http.Handler, timeout time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			controller := http.NewResponseController(w)
			if err := controller.SetReadDeadline(time.Now().Add(timeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				log.Printf("Set request body deadline: %v", err)
				http.Error(w, "Unable to read request safely", http.StatusInternalServerError)
				return
			}
			// net/http resets the deadline for the next request. Keep it while
			// the server drains an unread body after the handler returns.
		}
		next.ServeHTTP(w, r)
	})
}
