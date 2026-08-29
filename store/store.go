// Package store provides the core configuration management store.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Level represents a level in the config hierarchy.
type Level string

const (
	LevelGlobal    Level = "global"
	LevelEnv       Level = "environment"
	LevelService   Level = "service"
	LevelInstance  Level = "instance"
)

// Config represents a single configuration entry.
type Config struct {
	ID        string            `json:"id"`
	Path      string            `json:"path"` // global:/env:service:instance format
	Level     Level             `json:"level"`
	Namespace string            `json:"namespace"`
	Key       string            `json:"key"`
	Value     string            `json:"value"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	Version   int               `json:"version"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	UpdatedBy string            `json:"updated_by"`
	IsSecret  bool              `json:"is_secret"`
	Checksum  string            `json:"checksum"`
}

// ConfigVersion represents a snapshot of a config at a specific version.
type ConfigVersion struct {
	Config
	Version   int       `json:"version"`
	SavedAt   time.Time `json:"saved_at"`
	SavedBy   string    `json:"saved_by"`
	Operation string    `json:"operation"` // create, update, delete, rollback
}

// Diff represents the difference between two config versions.
type Diff struct {
	Path      string                 `json:"path"`
	From      int                    `json:"from_version"`
	To        int                    `json:"to_version"`
	Changes   map[string][2]string   `json:"changes"` // field -> [old, new]
	Timestamp time.Time              `json:"timestamp"`
}

// Store is the main configuration store.
type Store struct {
	mu        sync.RWMutex
	configs   map[string]*Config          // path -> config
	versions  map[string][]ConfigVersion  // path -> version history
	children  map[string][]string         // parent path -> child paths
	auditLog  []AuditEntry
	encrypter *Encrypter
}

// NewStore creates a new config store.
func NewStore(encrypter *Encrypter) *Store {
	return &Store{
		configs:   make(map[string]*Config),
		versions:  make(map[string][]ConfigVersion),
		children:  make(map[string][]string),
		auditLog:  make([]AuditEntry, 0),
		encrypter: encrypter,
	}
}

// Path constructs a hierarchical config path.
func Path(parts ...string) string {
	return strings.Join(parts, ":")
}

// ParsePath parses a config path into its components.
func ParsePath(path string) ([]string, error) {
	parts := strings.Split(path, ":")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid config path: %s (expected at least 2 parts)", path)
	}
	return parts, nil
}

// Create creates a new configuration entry.
func (s *Store) Create(path string, value string, isSecret bool, user string) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.configs[path]; exists {
		return nil, fmt.Errorf("config already exists: %s", path)
	}

	cfg := &Config{
		ID:        uuid.New().String(),
		Path:      path,
		Level:     s.inferLevel(path),
		Namespace: s.namespaceFromPath(path),
		Key:       s.keyFromPath(path),
		Value:     value,
		Version:   1,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
		UpdatedBy: user,
		IsSecret:  isSecret,
	}

	if isSecret && s.encrypter != nil {
		encrypted, err := s.encrypter.Encrypt([]byte(value))
		if err != nil {
			return nil, fmt.Errorf("encrypt config: %w", err)
		}
		cfg.Value = encrypted
	}

	cfg.Checksum = s.checksum(cfg.Value)
	s.configs[path] = cfg
	s.saveVersion(cfg, "create", user)
	s.addChildToParent(path)
	s.appendAudit(AuditEntry{
		Operation: "create",
		Path:      path,
		User:      user,
		Timestamp: time.Now().UTC(),
		Details:   fmt.Sprintf("version 1, secret=%v", isSecret),
	})

	return cfg, nil
}

// Get retrieves a configuration by path.
func (s *Store) Get(path string, decrypt bool) (*Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cfg, exists := s.configs[path]
	if !exists {
		return nil, fmt.Errorf("config not found: %s", path)
	}

	if cfg.IsSecret && decrypt && s.encrypter != nil {
		decrypted, err := s.encrypter.Decrypt(cfg.Value)
		if err != nil {
			return nil, fmt.Errorf("decrypt config: %w", err)
		}
		c := *cfg
		c.Value = string(decrypted)
		return &c, nil
	}

	return cfg, nil
}

// Update updates an existing configuration.
func (s *Store) Update(path string, value string, user string) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, exists := s.configs[path]
	if !exists {
		return nil, fmt.Errorf("config not found: %s", path)
	}

	oldValue := cfg.Value
	cfg.Version++
	cfg.UpdatedAt = time.Now().UTC()
	cfg.UpdatedBy = user

	if cfg.IsSecret && s.encrypter != nil {
		encrypted, err := s.encrypter.Encrypt([]byte(value))
		if err != nil {
			cfg.Value = oldValue
			cfg.Version--
			return nil, fmt.Errorf("encrypt config: %w", err)
		}
		cfg.Value = encrypted
	} else {
		cfg.Value = value
	}

	cfg.Checksum = s.checksum(cfg.Value)
	s.saveVersion(cfg, "update", user)
	s.appendAudit(AuditEntry{
		Operation: "update",
		Path:      path,
		User:      user,
		Timestamp: time.Now().UTC(),
		Details:   fmt.Sprintf("version %d", cfg.Version),
	})

	return cfg, nil
}

// Delete removes a configuration.
func (s *Store) Delete(path string, user string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, exists := s.configs[path]
	if !exists {
		return fmt.Errorf("config not found: %s", path)
	}

	delete(s.configs, path)
	s.saveVersion(cfg, "delete", user)
	s.removeChildFromParent(path)
	s.appendAudit(AuditEntry{
		Operation: "delete",
		Path:      path,
		User:      user,
		Timestamp: time.Now().UTC(),
		Details:   fmt.Sprintf("deleted version %d", cfg.Version),
	})

	return nil
}

// List returns all configs matching a path prefix.
func (s *Store) List(prefix string) []*Config {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*Config, 0)
	for path, cfg := range s.configs {
		if prefix == "" || strings.HasPrefix(path, prefix) {
			result = append(result, cfg)
		}
	}
	return result
}

// ListByLevel returns configs at a specific hierarchy level.
func (s *Store) ListByLevel(level Level) []*Config {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*Config, 0)
	for _, cfg := range s.configs {
		if cfg.Level == level {
			result = append(result, cfg)
		}
	}
	return result
}

// Rollback rolls back a config to a specific version.
func (s *Store) Rollback(path string, targetVersion int, user string) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	versions, exists := s.versions[path]
	if !exists || len(versions) == 0 {
		return nil, fmt.Errorf("no version history for: %s", path)
	}

	cfg, exists := s.configs[path]
	if !exists {
		return nil, fmt.Errorf("config not found: %s", path)
	}

	var target *ConfigVersion
	for _, v := range versions {
		if v.Version == targetVersion {
			target = &v
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("version %d not found for %s", targetVersion, path)
	}

	cfg.Version++
	cfg.Value = target.Value
	cfg.Checksum = target.Checksum
	cfg.UpdatedAt = time.Now().UTC()
	cfg.UpdatedBy = user

	s.saveVersion(cfg, "rollback", user)
	s.appendAudit(AuditEntry{
		Operation: "rollback",
		Path:      path,
		User:      user,
		Timestamp: time.Now().UTC(),
		Details:   fmt.Sprintf("rolled back to version %d, now at version %d", targetVersion, cfg.Version),
	})

	return cfg, nil
}

// Diff returns the diff between two versions.
func (s *Store) Diff(path string, fromVer, toVer int) (*Diff, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	versions, exists := s.versions[path]
	if !exists {
		return nil, fmt.Errorf("no version history for: %s", path)
	}

	var fromCfg, toCfg *ConfigVersion
	for i := range versions {
		if versions[i].Version == fromVer {
			fromCfg = &versions[i]
		}
		if versions[i].Version == toVer {
			toCfg = &versions[i]
		}
	}
	if fromCfg == nil || toCfg == nil {
		return nil, fmt.Errorf("version not found for diff")
	}

	diff := &Diff{
		Path:      path,
		From:      fromVer,
		To:        toVer,
		Changes:   make(map[string][2]string),
		Timestamp: time.Now().UTC(),
	}

	if fromCfg.Value != toCfg.Value {
		diff.Changes["value"] = [2]string{"(changed)", "(changed)"}
	}
	if fromCfg.IsSecret != toCfg.IsSecret {
		diff.Changes["is_secret"] = [2]string{fmt.Sprintf("%v", fromCfg.IsSecret), fmt.Sprintf("%v", toCfg.IsSecret)}
	}
	if fromCfg.Metadata != nil || toCfg.Metadata != nil {
		fm, _ := json.Marshal(fromCfg.Metadata)
		tm, _ := json.Marshal(toCfg.Metadata)
		if string(fm) != string(tm) {
			diff.Changes["metadata"] = [2]string{string(fm), string(tm)}
		}
	}

	return diff, nil
}

// GetVersions returns the full version history of a config.
func (s *Store) GetVersions(path string) []ConfigVersion {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.versions[path]
}

// GetAuditLog returns the full audit log.
func (s *Store) GetAuditLog() []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]AuditEntry, len(s.auditLog))
	copy(result, s.auditLog)
	return result
}

// --- internal helpers ---

func (s *Store) inferLevel(path string) Level {
	parts := strings.Split(path, ":")
	
	// Global scope: starts with "global"
	if parts[0] == "global" {
		return LevelGlobal
	}
	
	// Otherwise, level is determined by depth
	switch len(parts) {
	case 2:
		return LevelEnv
	case 3:
		return LevelService
	case 4, 5:
		return LevelInstance
	default:
		if len(parts) < 2 {
			return LevelGlobal
		}
		return LevelInstance
	}
}

func (s *Store) namespaceFromPath(path string) string {
	parts := strings.Split(path, ":")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func (s *Store) keyFromPath(path string) string {
	parts := strings.Split(path, ":")
	if len(parts) > 1 {
		return parts[len(parts)-1]
	}
	return path
}

func (s *Store) checksum(value string) string {
	// Simple checksum for integrity verification using sha256 truncated to hex
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])[:16]
}

func (s *Store) saveVersion(cfg *Config, operation, user string) {
	v := ConfigVersion{
		Config:    *cfg,
		Version:   cfg.Version,
		SavedAt:   time.Now().UTC(),
		SavedBy:   user,
		Operation: operation,
	}
	s.versions[cfg.Path] = append(s.versions[cfg.Path], v)
}

func (s *Store) addChildToParent(path string) {
	parts := strings.Split(path, ":")
	if len(parts) > 2 {
		parent := strings.Join(parts[:len(parts)-1], ":")
		s.children[parent] = append(s.children[parent], path)
	}
}

func (s *Store) removeChildFromParent(path string) {
	parts := strings.Split(path, ":")
	if len(parts) > 2 {
		parent := strings.Join(parts[:len(parts)-1], ":")
		children := s.children[parent]
		newChildren := make([]string, 0, len(children))
		for _, c := range children {
			if c != path {
				newChildren = append(newChildren, c)
			}
		}
		s.children[parent] = newChildren
	}
}

func (s *Store) appendAudit(entry AuditEntry) {
	s.auditLog = append(s.auditLog, entry)
}

// AuditEntry represents an audit log entry.
type AuditEntry struct {
	Operation string    `json:"operation"`
	Path      string    `json:"path"`
	User      string    `json:"user"`
	Timestamp time.Time `json:"timestamp"`
	Details   string    `json:"details"`
}

// Encrypter provides AES-256-GCM encryption/decryption.
type Encrypter struct {
	key []byte
}

// NewEncrypter creates a new encrypter with a 32-byte key.
func NewEncrypter(key []byte) (*Encrypter, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("key must be 32 bytes for AES-256, got %d", len(key))
	}
	return &Encrypter{key: key}, nil
}

// GenerateKey generates a random 32-byte AES-256 key.
func GenerateKey() []byte {
	key := make([]byte, 32)
	io.ReadFull(rand.Reader, key)
	return key
}

// Encrypt encrypts plaintext using AES-256-GCM.
func (e *Encrypter) Encrypt(plaintext []byte) (string, error) {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return fmt.Sprintf("%x", ciphertext), nil
}

// Decrypt decrypts hex-encoded ciphertext using AES-256-GCM.
func (e *Encrypter) Decrypt(cipherHex string) (string, error) {
	ciphertext := make([]byte, len(cipherHex)/2)
	for i := 0; i < len(cipherHex); i += 2 {
		fmt.Sscanf(cipherHex[i:i+2], "%02x", &ciphertext[i/2])
	}

	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}

	nonce, ct := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}
