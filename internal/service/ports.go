package service

import (
	"context"

	"fleetroll/internal/store"
)

type Transactor interface {
	WithinTx(context.Context, func(store.Repository) error) error
}

type Dependencies struct {
	Repository store.Repository
	Transactor Transactor
}

func (d Dependencies) validate() {
	if d.Repository == nil || d.Transactor == nil {
		panic("service dependencies require repository and transactor")
	}
}

type Page struct {
	Limit  int
	Offset int
}

func (p Page) normalized(maximum int) Page {
	if p.Limit <= 0 {
		p.Limit = 100
	}
	if p.Limit > maximum {
		p.Limit = maximum
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return p
}
