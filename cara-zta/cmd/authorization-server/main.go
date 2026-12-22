// Command authorization-server runs the CARA-ZTA PDP/PEP HTTP server (plan §8).
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cara-zta/internal/audit"
	"cara-zta/internal/server"
	"cara-zta/internal/session"
	"cara-zta/internal/ztapolicy"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	engine := flag.String("engine", "P1_cara", "P1_cara, B3_full, B1_per10s, or B0_static")
	fallback := flag.Float64("fallback", 0.5, "FallbackRatio for P1_cara")
	extraVars := flag.Int("extra-vars", 0, "optional extra policy attributes for G1-G5 scale testing")
	extraCons := flag.Int("extra-cons", 0, "optional extra constraints for G1-G5 scale testing")
	auditPath := flag.String("audit-log", "", "optional JSONL audit log file path")
	hmacSecret := flag.String("hmac-secret", "", "optional HMAC key for incoming signal verification")
	ttl := flag.Duration("decision-ttl", 10*time.Minute, "decision expiry TTL")
	flag.Parse()

	var al audit.Logger = audit.NopLogger{}
	var af *os.File
	if *auditPath != "" {
		var err error
		af, err = os.Create(*auditPath)
		if err != nil {
			log.Fatalf("audit log: %v", err)
		}
		defer af.Close()
		al = audit.NewJSONLLogger(af)
	}

	spec := ztapolicy.DefaultSpec()
	if *hmacSecret != "" {
		spec.HMACKey = []byte(*hmacSecret)
	}

	ctrl, err := session.NewController(session.Config{
		Spec:             spec,
		EngineKind:       *engine,
		FallbackRatio:    *fallback,
		DecisionTTL:      *ttl,
		ExtraVars:        *extraVars,
		ExtraConstraints: *extraCons,
		Audit:            al,
	})
	if err != nil {
		log.Fatalf("controller: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.New(ctrl),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("cara-zta authorization-server listening on %s (engine=%s extra=%dv/%dc)",
			*addr, *engine, *extraVars, *extraCons)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}
