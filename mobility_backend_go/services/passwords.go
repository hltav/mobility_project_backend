package services

import (
	"app/support/stopprofile"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"golang.org/x/crypto/argon2"
)

const (
	// The canonical users.password column is varchar(255).
	maxPasswordPHCLength = 255
	minArgonMemory       = 19456
	maxArgonMemory       = 65536
	minArgonIterations   = 2
	maxArgonIterations   = 6
	maxArgonParallelism  = 4
	minArgonSaltLength   = 16
	maxArgonSaltLength   = 32
	minArgonHashLength   = 32
	maxArgonHashLength   = 64
)

var phcEncoding = base64.RawStdEncoding.Strict()

type argonParameters struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
}

// Passwords hashes and verifies PHC strings using an application-wide work limit.
type Passwords struct {
	pepper     [32]byte
	params     argonParameters
	saltLength int
	hashLength int
	slots      chan struct{}
	derive     func([]byte, []byte, uint32, uint32, uint8, uint32) []byte
}

func newPasswords(env *config.Env) (*Passwords, error) {
	// Env.Value includes the raw value in parse errors.
	raw := env.String("PASSWORD_PEPPER", "")
	var pepper [32]byte
	if len(raw) != hex.EncodedLen(len(pepper)) {
		return nil, errors.New("PASSWORD_PEPPER must be set to 64 hexadecimal characters from 32 random bytes")
	}
	if _, err := hex.Decode(pepper[:], []byte(raw)); err != nil {
		return nil, errors.New("PASSWORD_PEPPER must be set to 64 hexadecimal characters from 32 random bytes")
	}
	return &Passwords{
		pepper: pepper,
		params: argonParameters{
			memory:      uint32(argonSetting(env, "ARGON2ID_MEMORY_KIB", 32768, minArgonMemory, maxArgonMemory)),
			iterations:  uint32(argonSetting(env, "ARGON2ID_ITERATIONS", 3, minArgonIterations, maxArgonIterations)),
			parallelism: uint8(argonSetting(env, "ARGON2ID_PARALLELISM", 1, 1, maxArgonParallelism)),
		},
		saltLength: argonSetting(env, "ARGON2ID_SALT_BYTES", 16, minArgonSaltLength, maxArgonSaltLength),
		hashLength: argonSetting(env, "ARGON2ID_HASH_BYTES", 32, minArgonHashLength, maxArgonHashLength),
		slots:      make(chan struct{}, argonSetting(env, "ARGON2ID_MAX_CONCURRENT", 2, 1, 8)),
		derive:     argon2.IDKey,
	}, nil
}

func argonSetting(env *config.Env, key string, fallback, minValue, maxValue int) int {
	return env.Value(key, fallback, func(value string) (int, error) {
		if parsed, ok := argonNumber(value, minValue, maxValue); ok {
			return parsed, nil
		}
		return fallback, fmt.Errorf("expected an integer between %d and %d", minValue, maxValue)
	})
}

func (p *Passwords) Hash(ctx context.Context, password string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	salt := make([]byte, p.saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", errors.New("could not generate password salt")
	}
	digest, err := p.key(ctx, password, salt, p.params, p.hashLength)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.params.memory, p.params.iterations, p.params.parallelism,
		phcEncoding.EncodeToString(salt), phcEncoding.EncodeToString(digest)), nil
}

// Verify performs work at the current policy for accounts with no usable hash.
// A dummy result can never authenticate a user.
func (p *Passwords) Verify(ctx context.Context, password, phc string) (bool, error) {
	params, salt, digest, valid := parsePasswordPHC(phc)
	if !valid {
		params = p.params
		salt, digest = make([]byte, p.saltLength), make([]byte, p.hashLength)
	}
	actual, err := p.key(ctx, password, salt, params, len(digest))
	if err != nil {
		return false, err
	}
	equal := subtle.ConstantTimeCompare(actual, digest) == 1
	return valid && equal, nil
}

func (p *Passwords) key(ctx context.Context, password string, salt []byte, params argonParameters, size int) ([]byte, error) {
	profile := stopprofile.From(ctx)
	finish := profile.Time("argon_slot_wait")
	select {
	case p.slots <- struct{}{}:
		finish()
		defer func() { <-p.slots }()
	case <-ctx.Done():
		finish()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Argon2 cannot be interrupted once started. Retain the slot until it completes.
	finish = profile.Time("password_hmac")
	mac := hmac.New(sha256.New, p.pepper[:])
	_, _ = mac.Write([]byte(password))
	input := mac.Sum(nil)
	finish()

	finish = profile.Time("argon2id")
	digest := p.derive(input, salt, params.iterations, params.memory, params.parallelism, uint32(size))
	finish()
	return digest, ctx.Err()
}

func parsePasswordPHC(phc string) (argonParameters, []byte, []byte, bool) {
	var params argonParameters
	if len(phc) > maxPasswordPHCLength || strings.ContainsAny(phc, "\r\n") {
		return params, nil, nil, false
	}
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return params, nil, nil, false
	}
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 || !strings.HasPrefix(fields[0], "m=") ||
		!strings.HasPrefix(fields[1], "t=") || !strings.HasPrefix(fields[2], "p=") {
		return params, nil, nil, false
	}
	memory, memoryOK := argonNumber(fields[0][2:], minArgonMemory, maxArgonMemory)
	iterations, iterationsOK := argonNumber(fields[1][2:], minArgonIterations, maxArgonIterations)
	parallelism, parallelismOK := argonNumber(fields[2][2:], 1, maxArgonParallelism)
	if !memoryOK || !iterationsOK || !parallelismOK {
		return params, nil, nil, false
	}
	salt, saltErr := phcEncoding.DecodeString(parts[4])
	digest, digestErr := phcEncoding.DecodeString(parts[5])
	if saltErr != nil || len(salt) < minArgonSaltLength || len(salt) > maxArgonSaltLength ||
		digestErr != nil || len(digest) < minArgonHashLength || len(digest) > maxArgonHashLength {
		return params, nil, nil, false
	}
	return argonParameters{uint32(memory), uint32(iterations), uint8(parallelism)}, salt, digest, true
}

func argonNumber(value string, minValue, maxValue int) (int, bool) {
	number, err := strconv.Atoi(value)
	return number, err == nil && number >= minValue && number <= maxValue && strconv.Itoa(number) == value
}
