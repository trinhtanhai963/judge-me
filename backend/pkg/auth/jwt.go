package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrInvalidToken = errors.New("auth: invalid token")
	ErrWrongType    = errors.New("auth: wrong token type")
)

// Token types, carried in the "typ" claim so a refresh token can never be
// replayed as an access token.
const (
	TokenAccess  = "access"
	TokenRefresh = "refresh"
)

type Claims struct {
	UserID      int32  `json:"uid"`
	Username    string `json:"usr"`
	IsStaff     bool   `json:"stf"`
	IsSuperuser bool   `json:"sup"`
	Type        string `json:"typ"`
	jwt.RegisteredClaims
}

type JWTManager struct {
	secret        []byte
	accessExpiry  time.Duration
	refreshExpiry time.Duration
}

func NewJWTManager(secret string, accessExpiry, refreshExpiry time.Duration) *JWTManager {
	return &JWTManager{
		secret:        []byte(secret),
		accessExpiry:  accessExpiry,
		refreshExpiry: refreshExpiry,
	}
}

func (m *JWTManager) Generate(userID int32, username string, isStaff, isSuperuser bool, typ string) (string, error) {
	ttl := m.accessExpiry
	if typ == TokenRefresh {
		ttl = m.refreshExpiry
	}
	now := time.Now()
	claims := Claims{
		UserID:      userID,
		Username:    username,
		IsStaff:     isStaff,
		IsSuperuser: isSuperuser,
		Type:        typ,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
}

// GeneratePair returns (accessToken, refreshToken).
func (m *JWTManager) GeneratePair(userID int32, username string, isStaff, isSuperuser bool) (string, string, error) {
	access, err := m.Generate(userID, username, isStaff, isSuperuser, TokenAccess)
	if err != nil {
		return "", "", err
	}
	refresh, err := m.Generate(userID, username, isStaff, isSuperuser, TokenRefresh)
	if err != nil {
		return "", "", err
	}
	return access, refresh, nil
}

// Parse validates the signature and expiry, and checks the token type.
func (m *JWTManager) Parse(token, wantType string) (*Claims, error) {
	parsed, err := jwt.ParseWithClaims(token, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		return m.secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return nil, err
	}
	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return nil, ErrInvalidToken
	}
	if claims.Type != wantType {
		return nil, ErrWrongType
	}
	return claims, nil
}
