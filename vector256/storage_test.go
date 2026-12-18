//go:build ignore

// this file requires gorm and sqlite driver and we cant add them to mostly's go.mod file
package vector256

import (
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	_ "gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type Article struct {
	ID        uint
	CreatedAt time.Time
	SearchEmbeds
}

func TestArticle(t *testing.T) {
	//articleText := "This is a test article. It contains some text to be indexed for search."
	em := Vector256{
		1:   42,
		255: 42,
	}
	article := Article{
		Embeddings: em,
	}

	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Article{}); err != nil {
		t.Fatal(err)
	}

	db.Create(&article)

	var retrievedArticle Article
	err = db.First(&retrievedArticle, 0).Error
	if err != nil {
		t.Fatal(err)
	}

	if retrievedArticle.ID != article.ID {
		t.Fatalf("ID mismatch: got %d, expected %d", retrievedArticle.ID, article.ID)
	}

	if retrievedArticle.CreatedAt.IsZero() {
		t.Fatalf("CreatedAt is zero: got %v, expected non-zero", retrievedArticle.CreatedAt)
	}

	if !retrievedArticle.Embeddings.Equals(em) {
		t.Fatalf("Embeddings mismatch: got %v, expected %v", retrievedArticle.Embeddings, em)
	}
	for i := range em { // in case our Equals method is not implemented correctly
		if retrievedArticle.Embeddings[i] != em[i] {
			t.Fatalf("Embeddings mismatch at index %d: got %v, expected %v", i, retrievedArticle.Embeddings[i], em[i])
		}
	}
}
