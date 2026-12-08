package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Weather next to the date, from Open-Meteo (https://open-meteo.com): free,
// open source, no account or key. Off by default. CasaDash asks it from the
// server, at most every 15 minutes, sending only the coordinates of the
// place the admin picked; browsers never contact it.

const (
	weatherAPI = "https://api.open-meteo.com/v1/forecast"
	geoAPI     = "https://geocoding-api.open-meteo.com/v1/search"
	weatherTTL = 15 * time.Minute
)

type weatherNow struct {
	Temp  float64 `json:"temp"`
	High  float64 `json:"high"`
	Low   float64 `json:"low"`
	Code  int     `json:"code"` // WMO weather code
	Day   bool    `json:"day"`
	Units string  `json:"units"`
	Place string  `json:"place,omitempty"` // admin only
}

type weatherCache struct {
	mu  sync.Mutex
	key string
	now *weatherNow
	err string
	at  time.Time
}

func (s *Server) handleWeather(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wt := s.loadSettings(ctx).Weather
	if !wt.Enabled {
		httpErr(w, http.StatusNotFound, "weather is off")
		return
	}
	now, err := s.currentWeather(ctx, wt)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	out := *now
	if s.isAuthed(r) {
		out.Place = wt.Place
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) currentWeather(ctx context.Context, wt Weather) (*weatherNow, error) {
	c := &s.weather
	c.mu.Lock()
	defer c.mu.Unlock()
	key := fmt.Sprintf("%.3f,%.3f,%s", wt.Lat, wt.Lon, wt.Units)
	ttl := weatherTTL
	if c.err != "" {
		ttl = 2 * time.Minute
	}
	if c.key == key && time.Since(c.at) < ttl {
		if c.now == nil {
			return nil, errors.New(c.err)
		}
		return c.now, nil
	}
	if c.key != key {
		c.now = nil // another place or unit
	}
	now, err := fetchWeather(ctx, s.weatherURL, wt)
	c.key, c.at = key, time.Now()
	if err != nil {
		c.err = err.Error()
		if c.now != nil {
			return c.now, nil // keep showing the last answer
		}
		return nil, err
	}
	c.now, c.err = now, ""
	return now, nil
}

func fetchWeather(ctx context.Context, api string, wt Weather) (*weatherNow, error) {
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(wt.Lat, 'f', 3, 64))
	q.Set("longitude", strconv.FormatFloat(wt.Lon, 'f', 3, 64))
	q.Set("current", "temperature_2m,weather_code,is_day")
	q.Set("daily", "temperature_2m_max,temperature_2m_min")
	q.Set("timezone", "auto")
	q.Set("forecast_days", "1")
	if wt.Units == "fahrenheit" {
		q.Set("temperature_unit", "fahrenheit")
	}
	var doc struct {
		Current struct {
			Temp  float64 `json:"temperature_2m"`
			Code  int     `json:"weather_code"`
			IsDay int     `json:"is_day"`
		} `json:"current"`
		Daily struct {
			Max []float64 `json:"temperature_2m_max"`
			Min []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := getJSON(ctx, api+"?"+q.Encode(), &doc); err != nil {
		return nil, fmt.Errorf("weather: %w", err)
	}
	now := &weatherNow{Temp: round1(doc.Current.Temp), Code: doc.Current.Code, Day: doc.Current.IsDay == 1, Units: wt.Units}
	if len(doc.Daily.Max) > 0 && len(doc.Daily.Min) > 0 {
		now.High, now.Low = round1(doc.Daily.Max[0]), round1(doc.Daily.Min[0])
	}
	return now, nil
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

type place struct {
	Name    string  `json:"name"`
	Region  string  `json:"region,omitempty"`
	Country string  `json:"country,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// handleWeatherPlaces looks up a place by name for the settings (admin).
func (s *Server) handleWeatherPlaces(w http.ResponseWriter, r *http.Request) {
	name := clip(r.URL.Query().Get("q"), 80)
	if len([]rune(name)) < 2 {
		writeJSON(w, http.StatusOK, []place{})
		return
	}
	q := url.Values{"name": {name}, "count": {"6"}, "format": {"json"}}
	var doc struct {
		Results []struct {
			Name    string  `json:"name"`
			Admin1  string  `json:"admin1"`
			Country string  `json:"country"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := getJSON(r.Context(), s.geoURL+"?"+q.Encode(), &doc); err != nil {
		httpErr(w, http.StatusBadGateway, "place search: "+err.Error())
		return
	}
	out := []place{}
	for _, p := range doc.Results {
		out = append(out, place{Name: clip(p.Name, 60), Region: clip(p.Admin1, 60), Country: clip(p.Country, 60), Lat: p.Lat, Lon: p.Lon})
	}
	writeJSON(w, http.StatusOK, out)
}

func getJSON(ctx context.Context, raw string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	req.Header.Set("User-Agent", "CasaDash")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return unwrapErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v); err != nil {
		return errors.New("unexpected answer")
	}
	return nil
}
