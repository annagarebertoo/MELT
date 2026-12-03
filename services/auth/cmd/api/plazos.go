package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// factorPlazos multiplica los timeouts internos. En Render vale 1; en una
// máquina lejos de las bases (Docker local contra Supabase/Atlas) se puede
// subir con MELT_TIMEOUT_FACTOR para que la latencia de red no corte los flujos.
var factorPlazos = func() float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("MELT_TIMEOUT_FACTOR")), 64)
	if err != nil || f < 1 {
		return 1
	}
	if f > 10 {
		return 10
	}
	return f
}()

func plazo(d time.Duration) time.Duration { return time.Duration(float64(d) * factorPlazos) }
