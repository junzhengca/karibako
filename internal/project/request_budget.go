package project

import (
	"errors"
	"time"
)

type RequestBudget struct {
	Limit  int    `json:"limit"`
	Window string `json:"window"`
}

func resolveRequestBudget(limit int, value string) (*RequestBudget, error) {
	if limit == 0 && value == "" {
		return nil, nil
	}
	window, err := time.ParseDuration(value)
	if err != nil || window <= 0 || limit <= 0 {
		return nil, errors.New("host grant requires positive request_limit and request_window")
	}
	return &RequestBudget{Limit: limit, Window: window.String()}, nil
}
