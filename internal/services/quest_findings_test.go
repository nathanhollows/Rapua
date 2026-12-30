package services_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/services"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var findingsStart = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func minute(n int) time.Time { return findingsStart.Add(time.Duration(n) * time.Minute) }

func viewed(run, objective string, at int) models.RunEvent {
	return models.RunEvent{
		RunCode: run, ObjectiveID: objective, Type: models.EventObjectiveViewed, CreatedAt: minute(at),
	}
}

func answered(run, objective string, at int, wrong string) models.RunEvent {
	data := models.BlockAnsweredData{}
	if wrong != "" {
		data.Submitted, _ = json.Marshal(map[string]string{"answer": wrong})
	}
	raw, _ := json.Marshal(data)
	return models.RunEvent{
		RunCode: run, ObjectiveID: objective, BlockID: objective + "-block",
		Type: models.EventBlockAnswered, CreatedAt: minute(at), Data: raw,
	}
}

func passed(run, objective string, at int) models.RunEvent {
	raw, _ := json.Marshal(models.ObjectiveContextCompletedData{Context: game.ContextObjectiveProof})
	return models.RunEvent{
		RunCode: run, ObjectiveID: objective, Type: models.EventObjectiveContextCompleted,
		CreatedAt: minute(at), Data: raw,
	}
}

func finishedRun(run string, at int) models.RunEvent {
	return models.RunEvent{RunCode: run, Type: models.EventRunCompleted, CreatedAt: minute(at)}
}

func findings(now int, open bool, events []models.RunEvent, pubs ...models.QuestPublication) services.Findings {
	root := models.Objective{ID: "root"}
	in := services.FindingsInput{
		Objectives:   []models.Objective{root},
		Events:       events,
		Publications: pubs,
		Open:         open,
		Now:          minute(now),
	}
	for i, id := range []string{"a", "b", "c"} {
		in.Objectives = append(in.Objectives, models.Objective{ID: id, ParentID: root.ID, Position: i})
		in.Blocks = append(in.Blocks, models.Block{
			ID: id + "-block", OwnerID: id, Type: "password", Context: game.ContextObjectiveProof,
		})
	}
	return services.BuildFindings(in)
}

func publication(open bool, at int, changed ...string) models.QuestPublication {
	raw, _ := json.Marshal(changed)
	return models.QuestPublication{Open: open, CreatedAt: minute(at), Changed: raw}
}

func counts(o services.ObjectiveFindings) [4]int {
	return [4]int{o.Passed, o.OnNow, o.WentQuiet, o.MovedOn}
}

func TestBuildFindings_EachTeamIsInOneState(t *testing.T) {
	passedOnly := [4]int{1, 0, 0, 0}
	onNow := [4]int{0, 1, 0, 0}
	quiet := [4]int{0, 0, 1, 0}
	movedOn := [4]int{0, 0, 0, 1}
	none := [4]int{}

	tests := []struct {
		name   string
		now    int
		open   bool
		events []models.RunEvent
		want   [4]int
	}{
		{"passed", 2, true, []models.RunEvent{answered("t", "a", 0, ""), passed("t", "a", 0)}, passedOnly},
		{"passing wins after any wait", 500, false,
			[]models.RunEvent{answered("t", "a", 0, "no"), passed("t", "a", 400)}, passedOnly},
		{"on it now", 6, true, []models.RunEvent{viewed("t", "a", 0)}, onNow},
		{"went quiet", 60, true, []models.RunEvent{viewed("t", "a", 0)}, quiet},
		{"nobody is active once closed", 1, false, []models.RunEvent{viewed("t", "a", 0)}, quiet},
		{"answered then opened another", 2, true,
			[]models.RunEvent{answered("t", "a", 0, "no"), viewed("t", "b", 1)}, movedOn},
		{"only looked then opened another", 2, true,
			[]models.RunEvent{viewed("t", "a", 0), viewed("t", "b", 1)}, none},
		{"came back", 3, true,
			[]models.RunEvent{answered("t", "a", 0, "no"), viewed("t", "b", 1), viewed("t", "a", 2)}, onNow},
		{"reading a passed reveal again does not count", 4, true,
			[]models.RunEvent{
				passed("t", "b", 0), answered("t", "a", 1, "no"), viewed("t", "b", 2),
			}, onNow},
		{"a finished run is never quiet", 100, true,
			[]models.RunEvent{answered("t", "a", 0, "no"), finishedRun("t", 1)}, movedOn},
		{"a finished run that only looked", 100, true,
			[]models.RunEvent{viewed("t", "a", 0), finishedRun("t", 1)}, none},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := findings(test.now, test.open, test.events)
			assert.Equal(t, test.want, counts(got.Objectives["a"]))
		})
	}
}

func TestBuildFindings_CountsRestartOnlyForChangedObjectives(t *testing.T) {
	events := []models.RunEvent{
		answered("t", "a", 0, "no"), answered("t", "b", 1, "no"), viewed("t", "c", 2),
	}

	whileOpen := findings(20, false, events, publication(true, 10, "a"))
	assert.Zero(t, whileOpen.Objectives["a"].Tried())
	assert.Equal(t, 1, whileOpen.Objectives["b"].Tried())

	closedAndUnplayed := findings(20, false, events, publication(false, 10, "a"))
	assert.Equal(t, 1, closedAndUnplayed.Objectives["a"].Tried(), "kept until a team next plays")

	closedThenPlayed := findings(20, true,
		append(events, viewed("u", "c", 15)), publication(false, 10, "a"))
	assert.Zero(t, closedThenPlayed.Objectives["a"].Tried())
}

func TestBuildFindings_AWrongAnswerCountsTeamsNotAttempts(t *testing.T) {
	got := findings(10, true, []models.RunEvent{
		answered("t", "a", 0, "Telephone"), answered("t", "a", 1, "telephone"),
		answered("u", "a", 2, " telephone "), answered("v", "a", 3, "phone"),
	}).Objectives["a"]

	require.Len(t, got.Wrong, 2)
	assert.Equal(t, 2, got.Wrong[0].Teams)
	assert.Equal(t, []string{"Telephone"}, got.Wrong[0].Values)
}

func TestBuildFindings_WorthALookNeedsEnoughTeams(t *testing.T) {
	quit := func(teams int) []models.RunEvent {
		var events []models.RunEvent
		for i := range teams {
			run := strconv.Itoa(i)
			events = append(events, answered(run, "a", i, "nope"), viewed(run, "b", i))
		}
		return events
	}

	assert.Empty(t, findings(30, false, quit(4)).Concerns, "too few teams have started")

	got := findings(30, false, quit(5)).WorthALook()
	require.Len(t, got, 2, "b is where all five went quiet, a where all five left")
	assert.Equal(t, "a", got[0].ObjectiveID)
	assert.Equal(t, services.FindingDidntFinish, got[0].Headline.Kind)
	require.NotNil(t, got[0].Also)
	assert.Equal(t, services.FindingSameWrong, got[0].Also.Kind)
}

func TestBuildFindings_ATruncatedPinIsNotAnAnswer(t *testing.T) {
	event := answered("t", "p", 0, "")
	event.Data = json.RawMessage(`{"submitted":{"pincode":"1"}}`)

	got := services.BuildFindings(services.FindingsInput{
		Objectives: []models.Objective{{ID: "root"}, {ID: "p", ParentID: "root"}},
		Blocks: []models.Block{{
			ID: "p-block", OwnerID: "p", Type: "pincode",
			Context: game.ContextObjectiveProof, Data: json.RawMessage(`{"pincode":"4821"}`),
		}},
		Events: []models.RunEvent{event},
		Open:   true,
		Now:    minute(1),
	})

	assert.Equal(t, 1, got.Objectives["p"].OnNow)
	assert.Empty(t, got.Objectives["p"].Wrong)
}

func TestBuildFindings_PlayBeforeARestartIsNotOnItNow(t *testing.T) {
	got := findings(3, true, []models.RunEvent{viewed("t", "a", 0)}, publication(true, 2, "a"))

	assert.Zero(t, got.Objectives["a"].Tried())
}

func TestBuildFindings_AnAnswerSinceAcceptedIsNotWrong(t *testing.T) {
	tests := map[string]struct{ kind, data, submitted string }{
		"password now matches":  {"password", `{"answer":"Harbor"}`, `{"answer":"harbor"}`},
		"quiz option deleted":   {"quiz", `{"options":[{"id":"a","correct":true}]}`, `{"selected_options":["gone"]}`},
		"quiz option now right": {"quiz", `{"options":[{"id":"a","correct":true}]}`, `{"selected_options":["a"]}`},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			event := answered("t", "p", 0, "")
			event.Data = json.RawMessage(`{"submitted":` + test.submitted + `}`)

			got := services.BuildFindings(services.FindingsInput{
				Objectives: []models.Objective{{ID: "root"}, {ID: "p", ParentID: "root"}},
				Blocks: []models.Block{{
					ID: "p-block", OwnerID: "p", Type: test.kind,
					Context: game.ContextObjectiveProof, Data: json.RawMessage(test.data),
				}},
				Events: []models.RunEvent{event},
				Now:    minute(1),
			})

			assert.Empty(t, got.Objectives["p"].Wrong)
			assert.Equal(t, 1, got.Objectives["p"].Tried())
		})
	}
}
