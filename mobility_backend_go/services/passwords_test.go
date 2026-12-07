package services

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"app/tests/fixtures"
)

func TestPasswordsArgon2id(t *testing.T) {
	passwords := fixturePasswords(t, nil)
	const password = "synthetic-long-password"
	hash, err := passwords.Hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	other, err := passwords.Hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	params, salt, digest, ok := parsePasswordPHC(hash)
	_, otherSalt, _, otherOK := parsePasswordPHC(other)
	if !ok || !otherOK || params != (argonParameters{32768, 3, 1}) || len(salt) != 16 ||
		len(digest) != 32 || string(salt) == string(otherSalt) || len(hash) != 97 {
		t.Fatal("unexpected Argon2id policy, encoding or salt reuse")
	}
	for input, want := range map[string]bool{password: true, "incorrect": false} {
		if got, err := passwords.Verify(t.Context(), input, hash); err != nil || got != want {
			t.Fatalf("Verify = %t, %v, want %t", got, err, want)
		}
	}

	// A policy change affects new hashes while existing supported PHC parameters still verify.
	updated := fixturePasswords(t, map[string]string{
		"ARGON2ID_MEMORY_KIB": "19456", "ARGON2ID_ITERATIONS": "2", "ARGON2ID_PARALLELISM": "2",
		"ARGON2ID_SALT_BYTES": "24", "ARGON2ID_HASH_BYTES": "40", "ARGON2ID_MAX_CONCURRENT": "1",
	})
	if got, err := updated.Verify(t.Context(), password, hash); err != nil || !got {
		t.Fatal("the new policy rejected a supported previous hash")
	}
	newHash, err := updated.Hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	params, salt, digest, ok = parsePasswordPHC(newHash)
	if !ok || params != (argonParameters{19456, 2, 2}) || len(salt) != 24 || len(digest) != 40 || cap(updated.slots) != 1 {
		t.Fatal("environment policy was not applied")
	}
}

func TestPasswordsInvalidHashesUseOneBoundedDerivation(t *testing.T) {
	passwords := fixturePasswords(t, nil)
	hash, err := passwords.Hash(t.Context(), "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(fixtures.PasswordPepper)
	if err != nil {
		t.Fatal("invalid synthetic pepper")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("fixture-password"))
	expectedInput := mac.Sum(nil)
	calls := 0
	passwords.derive = func(input []byte, salt []byte, time, memory uint32, threads uint8, size uint32) []byte {
		calls++
		if (argonParameters{memory, time, threads}) != passwords.params || len(salt) != 16 || size != 32 || !bytes.Equal(input, expectedInput) {
			t.Fatal("failed login did not use the current policy")
		}
		return make([]byte, size)
	}
	for name, encoded := range map[string]string{
		"wrong password with valid hash": hash,
		"absent or null hash":            "",
		"legacy bcrypt":                  string(legacy),
		"unsupported algorithm":          strings.Replace(hash, "argon2id", "argon2i", 1),
		"unsupported version":            strings.Replace(hash, "v=19", "v=16", 1),
		"excessive memory":               strings.Replace(hash, "m=32768", "m=65537", 1),
		"excessive iterations":           strings.Replace(hash, "t=3", "t=7", 1),
		"excessive parallelism":          strings.Replace(hash, "p=1", "p=5", 1),
		"low memory":                     strings.Replace(hash, "m=32768", "m=8", 1),
		"duplicate parameter":            strings.Replace(hash, ",p=1", ",p=1,p=1", 1),
		"noncanonical decimal":           strings.Replace(hash, "t=3", "t=03", 1),
		"padding":                        hash + "=",
		"newline":                        hash + "\n",
		"short digest":                   hash[:len(hash)-5],
		"oversized":                      hash + strings.Repeat("a", 255),
	} {
		t.Run(name, func(t *testing.T) {
			calls = 0
			if got, err := passwords.Verify(t.Context(), "fixture-password", encoded); err != nil || got || calls != 1 {
				t.Fatalf("invalid login result = %t, %v, derivations = %d", got, err, calls)
			}
		})
	}
}

func TestPasswordsRejectExcessiveConfiguration(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"PASSWORD_PEPPER":     fixtures.PasswordPepper,
		"ARGON2ID_MEMORY_KIB": "65537", "ARGON2ID_ITERATIONS": "7", "ARGON2ID_PARALLELISM": "5",
		"ARGON2ID_SALT_BYTES": "33", "ARGON2ID_HASH_BYTES": "65", "ARGON2ID_MAX_CONCURRENT": "9",
	})
	passwords, err := newPasswords(env)
	if err != nil {
		t.Fatal(err)
	}
	if env.Err() == nil || passwords.params != (argonParameters{32768, 3, 1}) ||
		passwords.saltLength != 16 || passwords.hashLength != 32 || cap(passwords.slots) != 2 {
		t.Fatal("invalid environment values escaped the configured bounds")
	}
}

func TestPasswordsLimitConcurrentWorkAndCancel(t *testing.T) {
	passwords := fixturePasswords(t, map[string]string{"ARGON2ID_MAX_CONCURRENT": "1"})
	active := make(chan struct{}, 2)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	passwords.derive = func(_ []byte, _ []byte, _, _ uint32, _ uint8, size uint32) []byte {
		active <- struct{}{}
		<-release
		return make([]byte, size)
	}
	running, cancelRunning := context.WithCancel(t.Context())
	defer cancelRunning()
	finished := make(chan error, 1)
	go func() {
		_, err := passwords.Hash(running, "fixture-password")
		finished <- err
	}()
	select {
	case <-active:
	case <-time.After(2 * time.Second):
		t.Fatal("hash did not acquire its slot")
	}
	cancelRunning()
	waiting, cancelWaiting := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancelWaiting()
	if got, err := passwords.Verify(waiting, "fixture-password", ""); got || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked verification = %t, %v", got, err)
	}
	select {
	case <-active:
		t.Fatal("a canceled active hash released the slot before finishing")
	default:
	}
	release <- struct{}{}
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled hash returned %v", err)
	}
}

func TestPasswordsPHPArgon2id(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("PHP CLI unavailable")
	}
	if err := exec.CommandContext(t.Context(), php, "-r", `exit(in_array('argon2id', password_algos(), true) ? 0 : 1);`).Run(); err != nil {
		t.Skip("PHP Argon2id unavailable")
	}
	const password = "synthetic-php-ã-fixture"
	passwords := fixturePasswords(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, php, "-r", `$key = hex2bin(rtrim(fgets(STDIN))); $mac = hash_hmac("sha256", stream_get_contents(STDIN), $key, true); echo password_hash($mac, PASSWORD_ARGON2ID, ['memory_cost'=>32768, 'time_cost'=>3, 'threads'=>1]);`)
	command.Stdin = strings.NewReader(fixtures.PasswordPepper + "\n" + password)
	phpHash, err := command.Output()
	if err != nil {
		t.Fatal("PHP could not create an Argon2id fixture")
	}
	if valid, err := passwords.Verify(ctx, password, string(phpHash)); err != nil || !valid {
		t.Fatal("Go rejected PHP Argon2id")
	}
	goHash, err := passwords.Hash(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	command = exec.CommandContext(ctx, php, "-r", `$hash = rtrim(fgets(STDIN)); $key = hex2bin(rtrim(fgets(STDIN))); $mac = hash_hmac("sha256", stream_get_contents(STDIN), $key, true); exit(password_verify($mac, $hash) ? 0 : 1);`)
	command.Stdin = strings.NewReader(goHash + "\n" + fixtures.PasswordPepper + "\n" + password)
	if err := command.Run(); err != nil {
		t.Fatal("PHP rejected Go Argon2id")
	}
}

func TestPasswordsRejectWrongOrMissingPepper(t *testing.T) {
	const password = "synthetic-pepper-test"
	passwords := fixturePasswords(t, nil)
	encoded, err := passwords.Hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}

	other := fixturePasswords(t, map[string]string{"PASSWORD_PEPPER": strings.Repeat("91", 32)})
	if got, err := other.Verify(t.Context(), password, encoded); err != nil || got {
		t.Fatal("a different pepper was accepted or caused an error")
	}

	params, salt, digest, valid := parsePasswordPHC(encoded)
	if !valid {
		t.Fatal("invalid Argon2id fixture")
	}
	legacyDigest := argon2.IDKey([]byte(password), salt, params.iterations, params.memory, params.parallelism, uint32(len(digest)))
	legacy := encoded[:strings.LastIndexByte(encoded, '$')+1] + phcEncoding.EncodeToString(legacyDigest)
	if got, err := passwords.Verify(t.Context(), password, legacy); err != nil || got {
		t.Fatal("a hash without pepper was accepted or caused an error")
	}
}

func fixturePasswords(t *testing.T, settings map[string]string) *Passwords {
	t.Helper()
	env := config.NewEnv(map[string]string{"PASSWORD_PEPPER": fixtures.PasswordPepper}).With(settings)
	passwords, err := newPasswords(env)
	if err != nil {
		t.Fatal(err)
	}
	return passwords
}
