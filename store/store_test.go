package store

import (
	"testing"
)

func TestEncrypter(t *testing.T) {
	key := []byte("01234567890123456789012345678901") // 32 bytes
	enc, err := NewEncrypter(key)
	if err != nil {
		t.Fatalf("NewEncrypter: %v", err)
	}

	plaintext := "super-secret-value"
	cipherHex, err := enc.Encrypt([]byte(plaintext))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	decrypted, err := enc.Decrypt(cipherHex)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}

	if decrypted != plaintext {
		t.Errorf("Decrypted mismatch: got %q, want %q", decrypted, plaintext)
	}
}

func TestStoreCreateAndGet(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	cfg, err := s.Create("global:db_host", "localhost:5432", false, "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if cfg.Path != "global:db_host" {
		t.Errorf("Path: got %q, want %q", cfg.Path, "global:db_host")
	}
	if cfg.Version != 1 {
		t.Errorf("Version: got %d, want 1", cfg.Version)
	}

	got, err := s.Get("global:db_host", false)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Value != "localhost:5432" {
		t.Errorf("Value: got %q, want %q", got.Value, "localhost:5432")
	}
}

func TestStoreCreateSecret(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	_, err := s.Create("global:api_key", "sk-secret-123", true, "test")
	if err != nil {
		t.Fatalf("Create secret: %v", err)
	}

	// Without decrypt, value should be encrypted
	got, _ := s.Get("global:db_host", false)
	if got != nil && got.Value == "sk-secret-123" {
		t.Error("Secret value should be encrypted when stored")
	}

	// With decrypt, value should be plaintext
	got, err = s.Get("global:api_key", true)
	if err != nil {
		t.Fatalf("Get decrypt: %v", err)
	}
	if got.Value != "sk-secret-123" {
		t.Errorf("Decrypted value: got %q, want %q", got.Value, "sk-secret-123")
	}
}

func TestStoreUpdate(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:timeout", "30", false, "test")
	cfg, err := s.Update("global:timeout", "60", "test")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if cfg.Version != 2 {
		t.Errorf("Version after update: got %d, want 2", cfg.Version)
	}

	got, _ := s.Get("global:timeout", false)
	if got.Value != "60" {
		t.Errorf("Updated value: got %q, want %q", got.Value, "60")
	}
}

func TestStoreDelete(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:temp", "value", false, "test")
	err := s.Delete("global:temp", "test")
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err = s.Get("global:temp", false)
	if err == nil {
		t.Error("Expected error after delete, got nil")
	}
}

func TestStoreList(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:a", "1", false, "test")
	s.Create("global:b", "2", false, "test")
	s.Create("production:a", "3", false, "test")

	configs := s.List("global:")
	if len(configs) != 2 {
		t.Errorf("List(global:) count: got %d, want 2", len(configs))
	}

	all := s.List("")
	if len(all) != 3 {
		t.Errorf("List('') count: got %d, want 3", len(all))
	}
}

func TestStoreVersions(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:counter", "0", false, "test")
	s.Update("global:counter", "1", "test")
	s.Update("global:counter", "2", "test")

	versions := s.GetVersions("global:counter")
	if len(versions) != 3 {
		t.Errorf("Version count: got %d, want 3", len(versions))
	}
}

func TestStoreRollback(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:setting", "v1", false, "test")
	s.Update("global:setting", "v2", "test")
	s.Update("global:setting", "v3", "test")

	cfg, err := s.Rollback("global:setting", 1, "test")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if cfg.Value != "v1" {
		t.Errorf("Rollback value: got %q, want %q", cfg.Value, "v1")
	}
	if cfg.Version != 4 {
		t.Errorf("Version after rollback: got %d, want 4", cfg.Version)
	}
}

func TestStoreDiff(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:color", "red", false, "test")
	s.Update("global:color", "blue", "test")

	diff, err := s.Diff("global:color", 1, 2)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.From != 1 || diff.To != 2 {
		t.Errorf("Diff versions: got %d->%d, want 1->2", diff.From, diff.To)
	}
}

func TestStoreAuditLog(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:x", "1", false, "alice")
	s.Update("global:x", "2", "bob")
	s.Delete("global:x", "charlie")

	log := s.GetAuditLog()
	if len(log) != 3 {
		t.Errorf("Audit log entries: got %d, want 3", len(log))
	}
}

func TestStoreDuplicateCreate(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:unique", "value", false, "test")
	_, err := s.Create("global:unique", "other", false, "test")
	if err == nil {
		t.Error("Expected error on duplicate create, got nil")
	}
}

func TestStoreUpdateNonexistent(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	_, err := s.Update("global:missing", "value", "test")
	if err == nil {
		t.Error("Expected error on update nonexistent, got nil")
	}
}

func TestStoreDeleteNonexistent(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	err := s.Delete("global:missing", "test")
	if err == nil {
		t.Error("Expected error on delete nonexistent, got nil")
	}
}

func TestStoreListByLevel(t *testing.T) {
	enc, _ := NewEncrypter([]byte("01234567890123456789012345678901"))
	s := NewStore(enc)

	s.Create("global:region", "us-east", false, "test")
	s.Create("production:replica_count", "2", false, "test")
	s.Create("production:myapp:timeout", "30", false, "test")

	global := s.ListByLevel(LevelGlobal)
	if len(global) != 1 {
		t.Errorf("Global level count: got %d, want 1", len(global))
	}

	env := s.ListByLevel(LevelEnv)
	if len(env) != 1 {
		t.Errorf("Env level count: got %d, want 1", len(env))
	}

	svc := s.ListByLevel(LevelService)
	if len(svc) != 1 {
		t.Errorf("Service level count: got %d, want 1", len(svc))
	}
}

func TestPathParsing(t *testing.T) {
	parts, err := ParsePath("global:production:myapp:db_host")
	if err != nil {
		t.Fatalf("ParsePath: %v", err)
	}
	if len(parts) != 4 {
		t.Errorf("Parts count: got %d, want 4", len(parts))
	}

	_, err = ParsePath("invalid")
	if err == nil {
		t.Error("Expected error on invalid path, got nil")
	}
}

func TestPathConstruction(t *testing.T) {
	p := Path("global", "production", "myapp", "db_host")
	if p != "global:production:myapp:db_host" {
		t.Errorf("Path: got %q", p)
	}
}

func TestGenerateKey(t *testing.T) {
	key := GenerateKey()
	if len(key) != 32 {
		t.Errorf("Key length: got %d, want 32", len(key))
	}
}

func TestEncrypterWrongKeySize(t *testing.T) {
	_, err := NewEncrypter([]byte("short"))
	if err == nil {
		t.Error("Expected error on short key, got nil")
	}
}

func TestStoreNilEncrypter(t *testing.T) {
	s := NewStore(nil)

	// Non-secret configs should work without encrypter
	cfg, err := s.Create("global:plain", "value", false, "test")
	if err != nil {
		t.Fatalf("Create without encrypter: %v", err)
	}
	if cfg.Value != "value" {
		t.Errorf("Value: got %q, want %q", cfg.Value, "value")
	}
}
