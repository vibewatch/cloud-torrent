package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	secretEnvelopeTag       = "aes-256-gcm-v1"
	pbkdf2SchemePrefix      = "pbkdf2-sha256$"
	defaultPBKDF2Iterations = 210000
	minPBKDF2Iterations     = 100000
)

type encryptedStateEnvelope struct {
	Enc        string `json:"_enc"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// HashPasswordPBKDF2 returns a salted PBKDF2-HMAC-SHA256 password hash suitable
// for use in --auth-file, AUTH, or profile PIN storage.
func HashPasswordPBKDF2(secret string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	derived, err := pbkdf2.Key(sha256.New, secret, salt, defaultPBKDF2Iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d$%s$%s",
		pbkdf2SchemePrefix,
		defaultPBKDF2Iterations,
		hex.EncodeToString(salt),
		hex.EncodeToString(derived),
	), nil
}

// verifyPasswordSecret supports both PBKDF2-SHA256 hashes (pbkdf2-sha256$iter$salt$hash)
// and legacy plaintext secrets using constant-time comparison.
func verifyPasswordSecret(stored, candidate string) bool {
	if strings.HasPrefix(stored, pbkdf2SchemePrefix) {
		rest := strings.TrimPrefix(stored, pbkdf2SchemePrefix)
		parts := strings.Split(rest, "$")
		if len(parts) != 3 {
			return false
		}
		iter, err := strconv.Atoi(parts[0])
		if err != nil || iter < minPBKDF2Iterations || iter > 5_000_000 {
			return false
		}
		salt, err := hex.DecodeString(parts[1])
		if err != nil || len(salt) < 8 {
			return false
		}
		want, err := hex.DecodeString(parts[2])
		if err != nil || len(want) < 16 {
			return false
		}
		got, err := pbkdf2.Key(sha256.New, candidate, salt, iter, len(want))
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(got, want) == 1
	}
	a := sha256.Sum256([]byte(stored))
	b := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// loadAuthFromFile reads a single user:password (or user:pbkdf2-sha256$...) line
// from a restricted credentials file so secrets do not appear in process listings.
func loadAuthFromFile(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", nil
	}
	info, err := os.Stat(trimmed)
	if err != nil {
		return "", fmt.Errorf("read auth file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("auth file must be a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		log.Printf("WARNING: auth file %s is readable by group/others (mode %04o); recommend chmod 0600", trimmed, info.Mode().Perm())
	}
	data, err := os.ReadFile(trimmed)
	if err != nil {
		return "", fmt.Errorf("read auth file: %w", err)
	}
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		user, pass, ok := strings.Cut(line, ":")
		if !ok || user == "" || pass == "" {
			return "", errors.New("auth file must contain a nonempty user:password line")
		}
		return line, nil
	}
	return "", errors.New("auth file contains no credentials")
}

func deriveKeyMaterial(raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil && len(decoded) == 32 {
		return decoded
	}
	sum := sha256.Sum256([]byte(trimmed))
	return sum[:]
}

func (s *Server) stateMasterKey() ([]byte, error) {
	s.secretKeyMu.Lock()
	defer s.secretKeyMu.Unlock()
	if len(s.secretKey) == 32 {
		return s.secretKey, nil
	}
	if envKey := strings.TrimSpace(os.Getenv("STATE_ENCRYPTION_KEY")); envKey != "" {
		s.secretKey = deriveKeyMaterial([]byte(envKey))
		return s.secretKey, nil
	}
	if keyFile := strings.TrimSpace(s.StateKeyFile); keyFile != "" {
		raw, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("read state key file: %w", err)
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			return nil, errors.New("state key file is empty")
		}
		s.secretKey = deriveKeyMaterial(raw)
		return s.secretKey, nil
	}
	dir := stateDirectory(s.ConfigPath)
	if dir == "" {
		return nil, nil
	}
	keyPath := filepath.Join(dir, ".master.key")
	if raw, err := os.ReadFile(keyPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		s.secretKey = deriveKeyMaterial(raw)
		return s.secretKey, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	encoded := []byte(hex.EncodeToString(buf) + "\n")
	if err := writeAtomicStateFile(keyPath, encoded); err != nil {
		return nil, err
	}
	s.secretKey = buf
	return s.secretKey, nil
}

func encryptStateSecrets(key, plaintext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid state encryption key length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, []byte(secretEnvelopeTag))
	env := encryptedStateEnvelope{
		Enc:        secretEnvelopeTag,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	return json.MarshalIndent(env, "", "  ")
}

func decryptStateSecrets(key, raw []byte) ([]byte, bool, error) {
	var env encryptedStateEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Enc == "" {
		// Plaintext legacy JSON file.
		return raw, false, nil
	}
	if env.Enc != secretEnvelopeTag {
		return nil, true, fmt.Errorf("unsupported encrypted state format %q", env.Enc)
	}
	if len(key) != 32 {
		return nil, true, errors.New("missing encryption key for encrypted state file")
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, true, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, true, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, true, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, true, err
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte(secretEnvelopeTag))
	if err != nil {
		return nil, true, err
	}
	return plain, true, nil
}

func (s *Server) writeEncryptedStateJSON(path string, value any) error {
	if path == "" {
		return nil
	}
	plain, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	key, err := s.stateMasterKey()
	if err != nil || len(key) != 32 {
		return writeAtomicStateFile(path, plain)
	}
	sealed, err := encryptStateSecrets(key, plain)
	if err != nil {
		return err
	}
	return writeAtomicStateFile(path, sealed)
}

func (s *Server) readEncryptedStateJSON(path string, target any) error {
	if path == "" {
		return os.ErrNotExist
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	key, keyErr := s.stateMasterKey()
	plain, wasEncrypted, err := decryptStateSecrets(key, raw)
	if err != nil {
		if wasEncrypted && keyErr != nil {
			return errors.Join(err, keyErr)
		}
		return err
	}
	return json.Unmarshal(plain, target)
}

// escapeCSVCell neutralizes spreadsheet formula injection (=, +, -, @, tab, CR)
// when exported CSV files are opened in Excel or LibreOffice Calc.
func escapeCSVCell(raw string) string {
	if raw == "" {
		return raw
	}
	switch raw[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + raw
	default:
		return raw
	}
}
