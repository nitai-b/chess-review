// Package chesscom reads finished games from the public chess.com data API.
package chesscom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound means the player (or month) does not exist.
var ErrNotFound = errors.New("not found on chess.com")

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func New() *Client {
	return &Client{BaseURL: "https://api.chess.com/pub", HTTP: &http.Client{Timeout: 60 * time.Second}}
}

type Side struct {
	Username string `json:"username"`
	Rating   int    `json:"rating"`
	Result   string `json:"result"`
}

type Game struct {
	URL         string `json:"url"`
	PGN         string `json:"pgn"`
	UUID        string `json:"uuid"`
	EndTime     int64  `json:"end_time"`
	Rated       bool   `json:"rated"`
	TimeClass   string `json:"time_class"`
	TimeControl string `json:"time_control"`
	Rules       string `json:"rules"`
	White       Side   `json:"white"`
	Black       Side   `json:"black"`
	// Only present when the game was already reviewed on chess.com.
	Accuracies *struct {
		White float64 `json:"white"`
		Black float64 `json:"black"`
	} `json:"accuracies"`
}

// Outcome returns the PGN-style result of the game.
func (g Game) Outcome() string {
	switch {
	case g.White.Result == "win":
		return "1-0"
	case g.Black.Result == "win":
		return "0-1"
	}
	return "1/2-1/2"
}

// Player checks that a player exists and returns the username chess.com uses.
func (c *Client) Player(ctx context.Context, username string) (string, error) {
	var p struct {
		Username string `json:"username"`
	}
	err := c.get(ctx, c.BaseURL+"/player/"+url.PathEscape(strings.ToLower(username)), &p)
	return p.Username, err
}

// Months lists the months with games as "2026/11", oldest first.
func (c *Client) Months(ctx context.Context, username string) ([]string, error) {
	var a struct {
		Archives []string `json:"archives"`
	}
	if err := c.get(ctx, c.BaseURL+"/player/"+url.PathEscape(strings.ToLower(username))+"/games/archives", &a); err != nil {
		return nil, err
	}
	months := make([]string, 0, len(a.Archives))
	for _, u := range a.Archives {
		if _, m, ok := strings.Cut(u, "/games/"); ok {
			months = append(months, m)
		}
	}
	return months, nil
}

// Games returns every game finished in a month given as "2026/11".
func (c *Client) Games(ctx context.Context, username, month string) ([]Game, error) {
	var a struct {
		Games []Game `json:"games"`
	}
	err := c.get(ctx, c.BaseURL+"/player/"+url.PathEscape(strings.ToLower(username))+"/games/"+month, &a)
	return a.Games, err
}

func (c *Client) get(ctx context.Context, u string, out any) error {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "chess-review/1.0")
		res, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		switch {
		case res.StatusCode == http.StatusOK:
			err = json.NewDecoder(res.Body).Decode(out)
			res.Body.Close()
			return err
		case res.StatusCode == http.StatusNotFound:
			res.Body.Close()
			return ErrNotFound
		case (res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500) && attempt < 4:
			wait := time.Duration(2<<attempt) * time.Second
			if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
				wait = min(time.Duration(s)*time.Second, 2*time.Minute)
			}
			res.Body.Close()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		default:
			res.Body.Close()
			return fmt.Errorf("chess.com answered %s", res.Status)
		}
	}
}
