package secrets

import (
	"bytes"
	"testing"
)

func TestSecretsRoundTripAndAAD(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	sealed, err := Encrypt(key, "account-a", []byte("private credential"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Decrypt(key, "account-a", sealed)
	if err != nil || string(plain) != "private credential" {
		t.Fatalf("plain=%q err=%v", plain, err)
	}
	if _, err = Decrypt(key, "account-b", sealed); err == nil {
		t.Fatal("ciphertext authenticated for the wrong account")
	}
}
