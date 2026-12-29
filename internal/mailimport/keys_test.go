package mailimport

import (
	"bytes"
	"testing"
)

// The key of a message (the spec's "Duplicates"): its Message-ID and Date
// when it has one, and the same whether read from the message or from the
// engine's fields; otherwise its bytes without Google's own headers.
func TestKeyByMessageIDAndDate(t *testing.T) {
	raw := []byte("From: a@x.test\r\nMessage-ID:  <ABC@X.test>\r\nDate: Mon, 07 Jun 2021\r\n 08:00:00 +0000\r\nSubject: s\r\n\r\nbody\r\n")
	same := []byte("Message-ID: <abc@x.test>\nDate: Mon, 07 Jun 2021 08:00:00 +0000\nX-Gmail-Labels: Inbox\n\nanother body\n")
	if !bytes.Equal(Key(raw), Key(same)) {
		t.Errorf("the same Message-ID and Date make the same key, whatever the body and folding")
	}
	date := " Mon, 07 Jun 2021 08:00:00 +0000"
	if !bytes.Equal(Key(raw), KeyOfFields([]string{"abc@x.test"}, &date)) {
		t.Errorf("the engine's fields make the same key as the message")
	}
	other := []byte("Message-ID: <abc@x.test>\r\nDate: Tue, 08 Jun 2021 08:00:00 +0000\r\n\r\nbody\r\n")
	if bytes.Equal(Key(raw), Key(other)) {
		t.Errorf("a reused Message-ID with another Date is another message")
	}
	if len(Key(raw)) != 32 {
		t.Errorf("a key is 32 bytes")
	}
}

func TestKeyWithoutMessageID(t *testing.T) {
	a := []byte("From: a@x.test\r\nSubject: s\r\n\r\nfirst\r\n")
	b := []byte("From: a@x.test\r\nSubject: s\r\n\r\nsecond\r\n")
	takeout := []byte("X-GM-THRID: 123\r\nFrom: a@x.test\r\nX-Gmail-Labels: Inbox,\r\n Starred\r\nSubject: s\r\n\r\nfirst\r\n")
	if bytes.Equal(Key(a), Key(b)) {
		t.Errorf("different bodies are different messages")
	}
	if !bytes.Equal(Key(a), Key(takeout)) {
		t.Errorf("Takeout's own headers do not change the key")
	}
	if KeyOfFields(nil, nil) != nil {
		t.Errorf("the engine's fields without a Message-ID make no key")
	}
}
