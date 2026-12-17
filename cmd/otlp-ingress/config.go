package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/otlp/ingress"
)

type config struct {
	listenAddress  string
	serverCertFile string
	serverKeyFile  string
	fleetOrigin    string
	fleetCAFile    string
	fleetCertFile  string
	fleetKeyFile   string
	gatewayOrigin  string
	cacheTTL       time.Duration
	cacheMax       int
	natsURL        string
}

func loadConfig(getenv func(string) string) (config, error) {
	if getenv == nil {
		return config{}, fmt.Errorf("environment reader is required")
	}
	c := config{
		listenAddress:  strings.TrimSpace(getenv("OTLP_INGRESS_LISTEN")),
		serverCertFile: strings.TrimSpace(getenv("OTLP_INGRESS_TLS_CERT_FILE")),
		serverKeyFile:  strings.TrimSpace(getenv("OTLP_INGRESS_TLS_KEY_FILE")),
		fleetOrigin:    strings.TrimSpace(getenv("OTLP_INGRESS_FLEET_ORIGIN")),
		fleetCAFile:    strings.TrimSpace(getenv("OTLP_INGRESS_FLEET_CA_FILE")),
		fleetCertFile:  strings.TrimSpace(getenv("OTLP_INGRESS_FLEET_CLIENT_CERT_FILE")),
		fleetKeyFile:   strings.TrimSpace(getenv("OTLP_INGRESS_FLEET_CLIENT_KEY_FILE")),
		gatewayOrigin:  strings.TrimSpace(getenv("OTLP_INGRESS_GATEWAY_ORIGIN")),
		cacheTTL:       30 * time.Second,
		cacheMax:       10000,
		natsURL:        strings.TrimSpace(getenv("OTLP_INGRESS_NATS_URL")),
	}
	for _, value := range []string{c.listenAddress, c.serverCertFile, c.serverKeyFile, c.fleetOrigin, c.fleetCertFile, c.fleetKeyFile, c.gatewayOrigin} {
		if value == "" {
			return config{}, fmt.Errorf("required OTLP ingress listener, TLS, Fleet, or Gateway setting is missing")
		}
	}
	if rawTTL := strings.TrimSpace(getenv("OTLP_INGRESS_VERIFY_CACHE_TTL")); rawTTL != "" {
		parsedTTL, err := time.ParseDuration(rawTTL)
		if err != nil || parsedTTL < 0 {
			return config{}, fmt.Errorf("invalid OTLP_INGRESS_VERIFY_CACHE_TTL %q", rawTTL)
		}
		c.cacheTTL = parsedTTL
	}
	if rawMax := strings.TrimSpace(getenv("OTLP_INGRESS_VERIFY_CACHE_MAX_ENTRIES")); rawMax != "" {
		parsedMax, err := strconv.Atoi(rawMax)
		if err != nil || parsedMax <= 0 {
			return config{}, fmt.Errorf("invalid OTLP_INGRESS_VERIFY_CACHE_MAX_ENTRIES %q", rawMax)
		}
		c.cacheMax = parsedMax
	}
	return c, nil
}

// fleetHTTPClient builds the authenticated client for Fleet requests.
func (c config) fleetHTTPClient() (*http.Client, error) {
	// Nil RootCAs selects runtime default roots. A configured CA replaces them.
	var roots *x509.CertPool
	if c.fleetCAFile != "" {
		caPEM, err := os.ReadFile(c.fleetCAFile)
		if err != nil {
			return nil, fmt.Errorf("read Fleet trust root: %w", err)
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("Fleet trust root is invalid")
		}
	}
	clientCertificate, err := tls.LoadX509KeyPair(c.fleetCertFile, c.fleetKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load Fleet client certificate: %w", err)
	}
	return &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{clientCertificate}},
	}}, nil
}

func (c config) handler() (http.Handler, func(), error) {
	fleetClient, err := c.fleetHTTPClient()
	if err != nil {
		return nil, nil, err
	}
	fleetVerifier, err := ingress.NewFleetVerifier(c.fleetOrigin, fleetClient)
	if err != nil {
		return nil, nil, err
	}
	var verifier ingress.Verifier = fleetVerifier
	closeEvictor := func() {}
	if c.cacheTTL > 0 {
		cached := ingress.NewCachedVerifier(fleetVerifier, ingress.CacheOptions{
			TTL:        c.cacheTTL,
			MaxEntries: c.cacheMax,
		})
		verifier = cached
		if c.natsURL != "" {
			stopEvictor, evictErr := ingress.StartNATSEvictor(c.natsURL, cached, slog.Default())
			if evictErr != nil {
				return nil, nil, evictErr
			}
			closeEvictor = stopEvictor
		}
	}
	h, err := ingress.NewHandler(verifier, c.gatewayOrigin, &http.Client{Timeout: 4 * time.Second})
	if err != nil {
		closeEvictor()
		return nil, nil, err
	}
	return h, closeEvictor, nil
}
