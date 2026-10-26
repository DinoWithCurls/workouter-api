package seed

import (
	"reflect"
	"testing"

	"workouter-api/internal/load"
)

func TestOnlyTrainedWeeksAreLoaded(t *testing.T) {
	files := []load.WeekFile{
		{Week: 6, Kind: "log", Name: "workout-log-week-6.json"},
		{Week: 6, Kind: "plan", Name: "week-6-plan.json"},
		{Week: 7, Kind: "plan", Name: "week-7-plan.json"},
	}
	keep, untrained := trainedOnly(files)
	if len(keep) != 2 || keep[0].Week != 6 || keep[1].Week != 6 {
		t.Errorf("kept %+v, want week 6's plan and log", keep)
	}
	if !reflect.DeepEqual(untrained, []string{"week-7-plan.json"}) {
		t.Errorf("untrained %v, want %v", untrained, []string{"week-7-plan.json"})
	}
}
