// ConfigVault - Configuration Management System
//
// A hierarchical configuration management system with encryption,
// versioning, audit logging, multi-region replication, and real-time
// config push via WebSocket and long-polling.
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/itsPremkumar/configvault/crdt"
	"github.com/itsPremkumar/configvault/server"
	"github.com/itsPremkumar/configvault/store"
)

var (
	Version   = "1.0.0"
	GitCommit = "dev"
	BuildTime = "unknown"
)

func main() {
	var (
		addr       = flag.String("addr", ":8080", "Server listen address")
		encryptKey = flag.String("encrypt-key", "", "Hex-encoded 32-byte AES-256 key")
		region     = flag.String("region", "local", "Replication region name")
		seed       = flag.Bool("seed", false, "Seed demo data on startup")
	)
	flag.Parse()

	// Initialize encryption
	var encKey []byte
	if *encryptKey != "" {
		var err error
		encKey, err = hex.DecodeString(*encryptKey)
		if err != nil {
			log.Fatalf("Invalid encryption key: %v", err)
		}
	} else {
		encKey = store.GenerateKey()
		log.Printf("Generated random encryption key: %s", hex.EncodeToString(encKey))
		log.Printf("WARNING: Set -encrypt-key to persist secrets across restarts")
	}

	encrypter, err := store.NewEncrypter(encKey)
	if err != nil {
		log.Fatalf("Failed to create encrypter: %v", err)
	}

	// Initialize core components
	s := store.NewStore(encrypter)
	replicator := crdt.NewReplicator(*region)

	// Register default regions for demo
	replicator.RegisterRegion("us-east", "http://us-east.configvault:8080")
	replicator.RegisterRegion("eu-west", "http://eu-west.configvault:8080")

	// Seed demo data if requested
	if *seed {
		seedData(s)
	}

	// Create server
	srv := server.NewServer(s, replicator)

	// Configure HTTP server
	httpSrv := &http.Server{
		Addr:         *addr,
		Handler:      srv.Router(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Print startup info
	log.Printf("ConfigVault %s (commit: %s, built: %s)", Version, GitCommit, BuildTime)
	log.Printf("Starting server on %s (region: %s)", *addr, *region)

	// Start
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server failed: %v", err)
	}
}

func seedData(s *store.Store) {
	s.Create("global:database_host", "localhost:5432", false, "seed")
	s.Create("global:database_port", "5432", false, "seed")
	s.Create("global:debug_mode", "false", false, "seed")
	s.Create("global:api_key", "sk-demo-key-12345", true, "seed")
	s.Create("production:database_host", "prod-db.internal:5432", false, "seed")
	s.Create("production:replica_count", "3", false, "seed")
	s.Create("staging:database_host", "staging-db.internal:5432", false, "seed")
	s.Create("staging:debug_mode", "true", false, "seed")
	s.Create("myapp:timeout", "30", false, "seed")
	s.Create("myapp:api_key", "sk-app-key-67890", true, "seed")
	s.Create("myapp:db_host", "db.myapp.internal:5432", false, "seed")
	s.Create("myapp:instance-1:port", "9001", false, "seed")
	s.Create("myapp:instance-2:port", "9002", false, "seed")
	log.Println("Seeded demo data")
}

// GetVersion returns version info.
func GetVersion() string {
	return fmt.Sprintf("%s (commit: %s, built: %s)", Version, GitCommit, BuildTime)
}

// PrintUsage prints usage info.
func PrintUsage() {
	fmt.Fprintf(os.Stderr, `ConfigVault v%s

Usage:
  configvault [flags]

Flags:
  -addr         Server listen address (default ":8080")
  -encrypt-key  Hex-encoded 32-byte AES-256 key
  -region       Replication region name (default "local")
  -seed         Seed demo data on startup

Environment:
  CONFIGVAULT_ADDR         Same as -addr
  CONFIGVAULT_ENCRYPT_KEY  Same as -encrypt-key
  CONFIGVAULT_REGION       Same as -region
`, Version)
}
