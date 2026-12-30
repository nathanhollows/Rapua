package services

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nathanhollows/Rapua/v8/blocks"
	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/models"
	"github.com/nathanhollows/Rapua/v8/navigation"
)

const (
	// Untuned guesses, set so one unlucky team does not read as a problem.
	findingsMinStarted = 5
	findingsMinTeams   = 3
	findingsMinShare   = 4 // A denominator: 4 means a quarter.
	WorthALookMax      = 3
)

// Block types whose answers are compared.
const (
	typePassword = "password"
	typePincode  = "pincode"
	typeQuiz     = "quiz"
)

// FindingKind names what was seen, never why: the events cannot tell.
type FindingKind string

const (
	FindingDidntFinish FindingKind = "didnt_finish"
	FindingSameWrong   FindingKind = "same_wrong_answer"
)

type FindingsInput struct {
	// Events must be oldest first.
	Events       []models.RunEvent
	Objectives   []models.Objective
	Blocks       []models.Block
	Publications []models.QuestPublication
	Open         bool
	Now          time.Time
}

type WrongAnswer struct {
	BlockID string
	// Values are option ids for a quiz, not their text.
	Values []string
	Teams  int
}

type ObjectiveFindings struct {
	ObjectiveID string
	// Since is the publish the counts restarted from, and zero if none has.
	Since     time.Time
	Passed    int
	OnNow     int
	WentQuiet int
	MovedOn   int
	Wrong     []WrongAnswer
}

func (o ObjectiveFindings) Tried() int {
	return o.Passed + o.OnNow + o.WentQuiet + o.MovedOn
}

func (o ObjectiveFindings) DidntFinish() int {
	return o.WentQuiet + o.MovedOn
}

type Finding struct {
	Kind   FindingKind
	Teams  int
	Tried  int
	Answer WrongAnswer
}

type Concern struct {
	ObjectiveID string
	Headline    Finding
	Also        *Finding
}

type Findings struct {
	Started    int
	Objectives map[string]ObjectiveFindings
	Concerns   []Concern
}

func (f Findings) Enough() bool {
	return f.Started >= findingsMinStarted
}

func (f Findings) WorthALook() []Concern {
	return f.Concerns[:min(len(f.Concerns), WorthALookMax)]
}

type teamTrace struct {
	run      string
	active   bool
	finished bool
	times    []time.Time
	passedAt map[string]time.Time
	answered map[string]bool
	seen     map[string]bool
	// last is the latest objective opened or answered that was not yet passed.
	last  string
	wrong []wrongSubmission
}

type wrongSubmission struct {
	objectiveID string
	blockID     string
	values      []string
}

// BuildFindings works from the events each time rather than storing results, so
// a team that comes back and passes stops counting as unfinished.
func BuildFindings(in FindingsInput) Findings {
	proofs := proofBlocks(in.Blocks)
	counted := countedObjectives(in.Objectives, proofs)
	cutoffs := countingSince(in.Publications, in.Events)
	traces := traceTeams(in.Events, cutoffs, proofs)
	markActive(traces, in.Open, in.Now)

	findings := Findings{Started: len(traces), Objectives: make(map[string]ObjectiveFindings, len(counted))}
	for _, id := range counted {
		findings.Objectives[id] = tallyObjective(id, traces, cutoffs[id])
	}
	if findings.Started >= findingsMinStarted {
		findings.Concerns = concerns(counted, findings.Objectives)
	}
	return findings
}

func proofBlocks(blocks []models.Block) map[string]models.Block {
	proofs := make(map[string]models.Block)
	for _, block := range blocks {
		if block.Context == game.ContextObjectiveProof {
			proofs[block.ID] = block
		}
	}
	return proofs
}

func countedObjectives(objectives []models.Objective, proofs map[string]models.Block) []string {
	asks := make(map[string]bool, len(proofs))
	for _, block := range proofs {
		asks[block.OwnerID] = true
	}
	counted := make([]string, 0, len(objectives))
	for _, objective := range navigation.InPlay(objectives) {
		if asks[objective.ID] {
			counted = append(counted, objective.ID)
		}
	}
	return counted
}

func markActive(traces []*teamTrace, open bool, now time.Time) {
	timesByRun := make(map[string][]time.Time, len(traces))
	for _, trace := range traces {
		timesByRun[trace.run] = trace.times
	}
	// Floored, so a quest too young to have a pace can still have a quiet team.
	pace := max(QuestBaseline(timesByRun), cadenceMinBaseline)
	for _, trace := range traces {
		status := runCadenceStatus(trace.times, pace, trace.finished, now)
		trace.active = open && !trace.finished && status != StatusStalled && status != StatusAbandoned
	}
}

func tallyObjective(id string, traces []*teamTrace, since time.Time) ObjectiveFindings {
	result := ObjectiveFindings{ObjectiveID: id, Since: since}
	wrong := newWrongTally()
	for _, trace := range traces {
		passedAt, passed := trace.passedAt[id]
		switch {
		case passed && passedAt.Before(since):
			continue
		case passed:
			result.Passed++
		case trace.last == id && trace.active && trace.seen[id]:
			result.OnNow++
		case trace.last == id && !trace.finished && trace.seen[id]:
			result.WentQuiet++
		case trace.answered[id]:
			result.MovedOn++
		default:
			continue
		}
		for _, submission := range trace.wrong {
			if submission.objectiveID == id {
				wrong.add(trace.run, submission)
			}
		}
	}
	result.Wrong = wrong.answers()
	return result
}

// A publish made while closed only restarts a count once a team plays, or the
// finding would vanish while the owner was still fixing it.
func countingSince(publications []models.QuestPublication, events []models.RunEvent) map[string]time.Time {
	var lastPlayed time.Time
	for _, event := range events {
		if slices.Contains(meaningfulTypes, event.Type) && event.CreatedAt.After(lastPlayed) {
			lastPlayed = event.CreatedAt
		}
	}

	since := make(map[string]time.Time)
	for _, publication := range publications {
		if !publication.Open && lastPlayed.Before(publication.CreatedAt) {
			continue
		}
		var changed []string
		if json.Unmarshal(publication.Changed, &changed) != nil {
			continue
		}
		for _, id := range changed {
			if publication.CreatedAt.After(since[id]) {
				since[id] = publication.CreatedAt
			}
		}
	}
	return since
}

func traceTeams(
	events []models.RunEvent, cutoffs map[string]time.Time, proofs map[string]models.Block,
) []*teamTrace {
	var traces []*teamTrace
	byRun := make(map[string]*teamTrace)
	for _, event := range events {
		if !slices.Contains(meaningfulTypes, event.Type) {
			continue
		}
		trace := byRun[event.RunCode]
		if trace == nil {
			trace = &teamTrace{
				run:      event.RunCode,
				passedAt: map[string]time.Time{},
				answered: map[string]bool{},
				seen:     map[string]bool{},
			}
			byRun[event.RunCode] = trace
			traces = append(traces, trace)
		}
		trace.record(event, !event.CreatedAt.Before(cutoffs[event.ObjectiveID]), proofs)
	}
	return traces
}

// Passes and position are kept even when not current: an old pass must not
// count again, and a team may still be there.
func (t *teamTrace) record(event models.RunEvent, current bool, proofs map[string]models.Block) {
	t.times = append(t.times, event.CreatedAt)

	id := event.ObjectiveID
	_, passed := t.passedAt[id]
	switch event.Type { //nolint:exhaustive // The rest only mark that the team was about.
	case models.EventRunCompleted:
		t.finished = true
	case models.EventObjectiveContextCompleted:
		var data models.ObjectiveContextCompletedData
		if json.Unmarshal(event.Data, &data) == nil && data.Context == game.ContextObjectiveProof {
			t.passedAt[id] = event.CreatedAt
		}
	case models.EventObjectiveViewed:
		if !passed {
			t.last = id
			t.seen[id] = t.seen[id] || current
		}
	case models.EventBlockAnswered:
		if passed {
			return
		}
		t.last = id
		if current {
			t.answer(event, proofs)
		}
	}
}

func (t *teamTrace) answer(event models.RunEvent, proofs map[string]models.Block) {
	id := event.ObjectiveID
	t.seen[id] = true
	block, isProof := proofs[event.BlockID]
	var data models.BlockAnsweredData
	if !isProof || json.Unmarshal(event.Data, &data) != nil {
		return
	}
	t.answered[id] = true
	if values := wrongValues(block, data.Submitted); values != nil && stillWrong(block, values) {
		t.wrong = append(t.wrong, wrongSubmission{objectiveID: id, blockID: block.ID, values: values})
	}
}

// Checklist and geofence submissions are progress rather than mistakes, and
// sorting orders rarely repeat.
func wrongValues(block models.Block, submitted json.RawMessage) []string {
	if len(submitted) == 0 {
		return nil
	}
	var payload struct {
		Answer   string   `json:"answer"`
		Pincode  string   `json:"pincode"`
		Scanned  string   `json:"scanned"`
		Selected []string `json:"selected_options"`
	}
	if json.Unmarshal(submitted, &payload) != nil {
		return nil
	}
	var value string
	switch block.Type {
	case typePassword:
		value = payload.Answer
	case typePincode:
		// Some older events hold only the first digit of a longer PIN.
		var data struct {
			Pincode string `json:"pincode"`
		}
		if json.Unmarshal(block.Data, &data) != nil || len(payload.Pincode) < len(data.Pincode) {
			return nil
		}
		value = payload.Pincode
	case "scan": //nolint:goconst // A block type, not the kit of the same name.
		value = payload.Scanned
	case typeQuiz:
		slices.Sort(payload.Selected)
		if len(payload.Selected) == 0 {
			return nil
		}
		return payload.Selected
	}
	if value = strings.TrimSpace(value); value == "" {
		return nil
	}
	return []string{value}
}

// wrongTally counts teams, so one team retrying a word cannot look like many.
type wrongTally struct {
	order []string
	first map[string]wrongSubmission
	teams map[string]map[string]bool
}

func newWrongTally() *wrongTally {
	return &wrongTally{first: map[string]wrongSubmission{}, teams: map[string]map[string]bool{}}
}

func (w *wrongTally) add(run string, submission wrongSubmission) {
	key := submission.blockID + "\x00" + strings.ToLower(strings.Join(submission.values, "\x00"))
	if w.teams[key] == nil {
		w.order = append(w.order, key)
		w.first[key] = submission
		w.teams[key] = map[string]bool{}
	}
	w.teams[key][run] = true
}

func (w *wrongTally) answers() []WrongAnswer {
	answers := make([]WrongAnswer, 0, len(w.order))
	for _, key := range w.order {
		answers = append(answers, WrongAnswer{
			BlockID: w.first[key].blockID,
			Values:  w.first[key].values,
			Teams:   len(w.teams[key]),
		})
	}
	slices.SortFunc(answers, func(a, b WrongAnswer) int {
		return cmp.Or(
			cmp.Compare(b.Teams, a.Teams),
			cmp.Compare(strings.ToLower(strings.Join(a.Values, " ")), strings.ToLower(strings.Join(b.Values, " "))),
			cmp.Compare(a.BlockID, b.BlockID),
		)
	})
	return answers
}

func worthShowing(teams, tried int) bool {
	return teams >= findingsMinTeams && teams*findingsMinShare >= tried
}

func concerns(order []string, objectives map[string]ObjectiveFindings) []Concern {
	var found []Concern
	for _, id := range order {
		result := objectives[id]
		tried := result.Tried()
		var seen []Finding
		if worthShowing(result.DidntFinish(), tried) {
			seen = append(seen, Finding{Kind: FindingDidntFinish, Teams: result.DidntFinish(), Tried: tried})
		}
		if len(result.Wrong) > 0 && worthShowing(result.Wrong[0].Teams, tried) {
			seen = append(seen, Finding{
				Kind: FindingSameWrong, Teams: result.Wrong[0].Teams, Tried: tried, Answer: result.Wrong[0],
			})
		}
		if len(seen) == 0 {
			continue
		}
		concern := Concern{ObjectiveID: id, Headline: seen[0]}
		if len(seen) > 1 {
			concern.Also = &seen[1]
		}
		found = append(found, concern)
	}
	slices.SortStableFunc(found, func(a, b Concern) int {
		// Cross-multiplied to avoid floats.
		return cmp.Compare(b.Headline.Teams*a.Headline.Tried, a.Headline.Teams*b.Headline.Tried)
	})
	return found
}

// stillWrong drops answers that a published fix has since made right, or whose
// option is gone: kept, they would contradict the quest they are shown beside.
func stillWrong(block models.Block, values []string) bool {
	switch block.Type {
	case "password", "pincode":
		var data struct {
			Answer  string `json:"answer"`
			Pincode string `json:"pincode"`
		}
		if json.Unmarshal(block.Data, &data) != nil {
			return true
		}
		accepted := data.Answer
		if block.Type == typePincode {
			accepted = data.Pincode
		}
		return !strings.EqualFold(values[0], strings.TrimSpace(accepted))
	case "scan":
		var scan blocks.ScanBlock
		return json.Unmarshal(block.Data, &scan) != nil || !scan.Matches(values[0])
	case typeQuiz:
		return stillWrongChoice(block.Data, values)
	}
	return true
}

func stillWrongChoice(raw json.RawMessage, selected []string) bool {
	var quiz blocks.QuizBlock
	if json.Unmarshal(raw, &quiz) != nil {
		return true
	}
	correct := make(map[string]bool, len(quiz.Options))
	total := 0
	for _, option := range quiz.Options {
		correct[option.ID] = option.IsCorrect
		if option.IsCorrect {
			total++
		}
	}
	right := 0
	for _, id := range selected {
		isCorrect, exists := correct[id]
		if !exists {
			return false
		}
		if isCorrect {
			right++
		}
	}
	if quiz.MultipleChoice {
		return right != total || len(selected) != total
	}
	return right != 1 || len(selected) != 1
}
