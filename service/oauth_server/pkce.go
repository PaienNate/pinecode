package oauth_server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
)

// PKCE 方法常量
const (
	CodeChallengeMethodS256  = "S256"
	CodeChallengeMethodPlain = "plain"

	minCodeVerifierLen = 43
	maxCodeVerifierLen = 128
)

// VerifyPKCE 验证 PKCE code_verifier
func VerifyPKCE(codeVerifier, codeChallenge, method string) bool {
	if codeChallenge == "" {
		// 如果没有 challenge，则不需要验证
		return true
	}

	if len(codeVerifier) < minCodeVerifierLen || len(codeVerifier) > maxCodeVerifierLen {
		return false
	}

	switch method {
	case CodeChallengeMethodS256:
		return verifySHA256(codeVerifier, codeChallenge)
	case CodeChallengeMethodPlain, "": // RFC 7636 §4.3: omitted method defaults to "plain"
		return subtle.ConstantTimeCompare([]byte(codeVerifier), []byte(codeChallenge)) == 1
	default:
		return false
	}
}

// verifySHA256 使用 SHA256 验证 PKCE
// code_challenge = BASE64URL(SHA256(code_verifier))
func verifySHA256(codeVerifier, codeChallenge string) bool {
	hash := sha256.Sum256([]byte(codeVerifier))
	computed := base64URLEncode(hash[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(codeChallenge)) == 1
}

// base64URLEncode Base64 URL 编码（无填充）
func base64URLEncode(data []byte) string {
	encoded := base64.URLEncoding.EncodeToString(data)
	return strings.TrimRight(encoded, "=")
}

// GenerateCodeChallenge 生成 code_challenge（用于测试）
func GenerateCodeChallenge(codeVerifier, method string) string {
	switch method {
	case CodeChallengeMethodS256:
		hash := sha256.Sum256([]byte(codeVerifier))
		return base64URLEncode(hash[:])
	case CodeChallengeMethodPlain, "":
		return codeVerifier
	default:
		return ""
	}
}

// ValidateCodeChallengeMethod 验证 code_challenge_method 是否有效
func ValidateCodeChallengeMethod(method string) bool {
	switch method {
	case "", CodeChallengeMethodS256, CodeChallengeMethodPlain:
		return true
	default:
		return false
	}
}
