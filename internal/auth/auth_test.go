// create and validate JWTs, and that expired tokens are rejected and JWTs signed with the wrong secret are rejected
package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestJWT(t *testing.T) {
	userID := uuid.New()
	tokenSecret := "mysecretkey"
	expiresIn := time.Minute * 5

	// Create JWT
	token, err := MakeJWT(userID, tokenSecret, expiresIn)
	if err != nil {
		t.Fatalf("Failed to create JWT: %v", err)
	}

	// Validate JWT
	returnedUserID, err := ValidateJWT(token, tokenSecret)
	if err != nil {
		t.Fatalf("Failed to validate JWT: %v", err)
	}
	if returnedUserID != userID {
		t.Fatalf("Expected user ID %v, got %v", userID, returnedUserID)
	}

	// Test expired token
	expiredToken, err := MakeJWT(userID, tokenSecret, -time.Minute)
	if err != nil {
		t.Fatalf("Failed to create expired JWT: %v", err)
	}
	_, err = ValidateJWT(expiredToken, tokenSecret)
	if err == nil {
		t.Fatal("Expected error for expired token, got none")
	}

	// Test token with wrong secret
	_, err = ValidateJWT(token, "wrongsecret")
	if err == nil {
		t.Fatal("Expected error for token with wrong secret, got none")
	}
}
