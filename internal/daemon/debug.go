package daemon

import (
	"log"
	"os"
)

// debugOn turns on the daemon's debug lines: LASAGNA_DEBUG set to anything
// but "" or "0" when it starts.
var debugOn = func() bool {
	v := os.Getenv("LASAGNA_DEBUG")
	return v != "" && v != "0"
}()

// debugf logs a line only with LASAGNA_DEBUG on: what the daemon heard and
// did, for chasing a problem that comes and goes.
func debugf(format string, args ...any) {
	if debugOn {
		log.Printf("debug: "+format, args...)
	}
}
