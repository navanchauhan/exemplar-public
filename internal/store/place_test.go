package store

import (
	"errors"
	"testing"
)

// IDs are random, so two places holding one is not something a client can bring about.
func TestThreadHeldTwiceIsRefused(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := &Principal{Role: "owner", Name: "Author"}
	put := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var docs []string
	for range 2 {
		d, _, err := s.Create(owner, NewDoc{Text: "# Tides"})
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, d.ID)
	}
	put(`INSERT INTO threads(id,doc_id,kind,base,author,author_key,created) VALUES('twice',?,'comment',1,'{}','','')`, docs[0])
	if at, err := placeOfThread(s.db, owner, "twice"); err != nil || at.Doc != docs[0] {
		t.Fatal(at, err)
	}
	put(`INSERT INTO reviews(id,doc_id,author,author_key,base,summary,created) VALUES('twice',?,'{}','',1,'','')`, docs[1])
	if _, err := placeOfThread(s.db, owner, "twice"); !errors.Is(err, errNotFound) {
		t.Fatal("one ID in two documents was accepted:", err)
	}
	if _, _, err := s.Reply(owner, Place{}, "twice", "x", "", "", nil); !errors.Is(err, errNotFound) {
		t.Fatal("a reply went to one of two places:", err)
	}
}
