package api

import (
	"context"
	"fmt"
	"net/http"

	"workouter-api/internal/daycontext"
	"workouter-api/internal/store"
)

// OffPlanOption is a movement the app can offer for off-plan work, with what it was
// last logged at so the app can pre-fill it the way it pre-fills a planned
// set. The app shows the last load; it does not decide one.
type OffPlanOption struct {
	PatternID  string    `json:"patternId"`
	Implements []string  `json:"implements"`
	Last       *LastLoad `json:"last,omitempty"`
	// LimitedBy is the open issues and holds on this movement, so the app can
	// show why a load is held.
	LimitedBy []Limit `json:"limitedBy,omitempty"`
}

// Limit is an open issue or hold on a movement: its id and level.
type Limit struct {
	ID    string `json:"id"`
	Level string `json:"level"`
}

// LeftOut is a movement of the day's type that is not offered, and why:
// excluded from every plan, or blocked by these open issues and holds.
type LeftOut struct {
	PatternID string   `json:"patternId"`
	Excluded  bool     `json:"excluded,omitempty"`
	BlockedBy []string `json:"blockedBy,omitempty"`
}

// OffPlanOffer is a day's off-plan options and what was left out of them.
type OffPlanOffer struct {
	Movements []OffPlanOption
	LeftOut   []LeftOut
}

// LastLoad is the load a movement was last logged at, and in which week.
type LastLoad struct {
	WeightKg  float64 `json:"weightKg"`
	Implement string  `json:"implement,omitempty"`
	Week      int     `json:"week"`
}

// Movements lists the off-plan options for a day type in a week.
type Movements interface {
	Options(ctx context.Context, week int, dayType string) (OffPlanOffer, error)
}

// StoreMovements reads the options from the store, through the same context
// the agent's candidates come from, so exclusions and blocks agree.
type StoreMovements struct {
	DB    *store.DB
	Rules []byte
}

// Options is the off-plan offer for one day type in a week, each movement with
// the last load it was logged at.
func (m StoreMovements) Options(ctx context.Context, week int, dayType string) (OffPlanOffer, error) {
	c, err := daycontext.Source{Rules: m.Rules, DB: m.DB}.Load(ctx, PersonID, week)
	if err != nil {
		return OffPlanOffer{}, err
	}
	// The latest row of each movement up to and including this week: a load
	// logged earlier this week is the one to pre-fill.
	hist, err := m.DB.History(ctx, 1, week)
	if err != nil {
		return OffPlanOffer{}, err
	}
	ids, left := c.OffPlan(dayType)
	out := OffPlanOffer{Movements: []OffPlanOption{}, LeftOut: leftOut(left)}
	for _, id := range ids {
		o := OffPlanOption{PatternID: id, Implements: c.Implements(id)}
		if o.Implements == nil {
			o.Implements = []string{}
		}
		// A load of 0 is cardio or bodyweight: nothing to pre-fill.
		if rows := hist[id]; len(rows) > 0 && rows[len(rows)-1].CarriedLoadKg != nil && *rows[len(rows)-1].CarriedLoadKg > 0 {
			g := rows[len(rows)-1]
			o.Last = &LastLoad{WeightKg: *g.CarriedLoadKg, Week: g.Week}
			switch {
			case g.Implement != nil:
				o.Last.Implement = *g.Implement
			case !g.ImplementOutgrown && len(o.Implements) > 0:
				// History leaves out the first listed implement, as its line does.
				o.Last.Implement = o.Implements[0]
			}
		}
		for _, cs := range c.Limits(id) {
			o.LimitedBy = append(o.LimitedBy, Limit{ID: cs.ID, Level: cs.Level})
		}
		out.Movements = append(out.Movements, o)
	}
	return out, nil
}

func leftOut(left []daycontext.LeftOut) []LeftOut {
	out := make([]LeftOut, 0, len(left))
	for _, l := range left {
		out = append(out, LeftOut{PatternID: l.PatternID, Excluded: l.Excluded, BlockedBy: l.BlockedBy})
	}
	return out
}

func (s *Server) dayMovements(w http.ResponseWriter, r *http.Request) {
	week, day, ok := weekDayParams(w, r)
	if !ok {
		return
	}
	profile, ok := s.profileOf(w, r, http.StatusConflict)
	if !ok {
		return
	}
	sch, err := readSchedule(profile)
	if err != nil {
		s.fail(w, err)
		return
	}
	// A day past the split is a rest day: it offers cardio.
	dayType := "rest"
	if day <= len(sch.Split) {
		dayType = sch.Split[day-1]
	}
	offer, err := s.Movements.Options(r.Context(), week, dayType)
	if err != nil {
		s.fail(w, fmt.Errorf("week %d day %d movements: %w", week, day, err))
		return
	}
	if offer.Movements == nil {
		offer.Movements = []OffPlanOption{}
	}
	if offer.LeftOut == nil {
		offer.LeftOut = []LeftOut{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"day": day, "type": dayType, "movements": offer.Movements, "leftOut": offer.LeftOut})
}
