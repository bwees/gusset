package schema

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"github.com/bwees/gusset/apperr"

	"github.com/skudra-go/ant"
)

// Model has the columns that most tables need. A new row gets its ID and its times.
type Model[T any] struct {
	ID        ID[T]     `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (Model[T]) Configure(b *ant.ModelBuilder[Model[T]]) {
	ant.GenerateKey(b, &ant.Fields[Model[T]]().ID, NewID[T])
}

// ID is the key of one row of T. The IDs of two tables are two types: the compiler refuses to mix them.
type ID[T any] struct{ uuid.UUID }

// NewID makes a UUID version 7. IDs from one process sort in the order of creation.
func NewID[T any]() ID[T] { return ID[T]{uuid.NewV7()} }

func ParseID[T any](text string) (ID[T], error) {
	v, err := uuid.Parse(text)
	if err != nil {
		return ID[T]{}, apperr.Invalid("%q is not a UUID", text)
	}
	return ID[T]{v}, nil
}

func (id ID[T]) IsZero() bool { return id.UUID == uuid.Nil() }

func (id ID[T]) Value() (driver.Value, error) { return id.String(), nil }

func (id *ID[T]) Scan(src any) error {
	switch v := src.(type) {
	case string:
		return id.UnmarshalText([]byte(v))
	case []byte:
		return id.UnmarshalText(v)
	}
	return fmt.Errorf("schema: cannot read %T as an ID", src)
}

// ColumnType tells the migrations the type of the column.
func (ID[T]) ColumnType(string) string { return "text" }

// List is a JSON column with a list. In Go, JSON and OpenAPI, it is a normal slice.
type List[T any] []T

func (l List[T]) Value() (driver.Value, error) {
	if l == nil {
		l = List[T]{}
	}
	text, err := json.Marshal([]T(l))
	return string(text), err
}

func (l *List[T]) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*l = List[T]{}
		return nil
	case string:
		return json.Unmarshal([]byte(v), (*[]T)(l))
	case []byte:
		return json.Unmarshal(v, (*[]T)(l))
	}
	return fmt.Errorf("schema: cannot read %T as a list", src)
}

func (List[T]) ColumnType(string) string { return "text" }
