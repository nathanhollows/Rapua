package services

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nathanhollows/Rapua/v8/game"
	"github.com/nathanhollows/Rapua/v8/internal/repositories"
	"github.com/nathanhollows/Rapua/v8/models"
)

// ErrNothingToExport means no part of the data was asked for.
var ErrNothingToExport = errors.New("nothing was chosen to download")

const (
	columnCode    = "code"
	columnType    = "type"
	columnQuestID = "quest_id"
	columnPoints  = "points"
)

// DataExportParts says what goes into a download.
type DataExportParts struct {
	Runs, Events, Quest, Images bool
}

type runSummariser interface {
	GetQuestRunSummaries(ctx context.Context, questID string) (map[string]RunSummary, error)
}

type runLister interface {
	FindAll(ctx context.Context, questID string) ([]models.Run, error)
}

type uploadSearcher interface {
	SearchByCriteria(ctx context.Context, criteria map[string]string) ([]*models.Upload, error)
}

type publicationLister interface {
	All(ctx context.Context, questID string) ([]models.QuestPublication, error)
}

type originLister interface {
	ByQuest(ctx context.Context, questID string) ([]models.CopyOrigin, error)
}

type editLister interface {
	List(ctx context.Context, questID string, limit int) ([]models.QuestEdit, error)
}

// DataExportService gathers a quest's data for analysis outside Rapua. Nothing
// is anonymised or left out: that is for whoever downloads it to decide.
type DataExportService struct {
	logger     *slog.Logger
	runs       runLister
	summaries  runSummariser
	events     repositories.RunEventRepository
	objectives repositories.ObjectiveRepository
	uploads    uploadSearcher
	quests     GameAPIExporter
	edits      editLister
	published  publicationLister
	origins    originLister
	uploadsDir string
}

// NewDataExportService creates a new DataExportService.
func NewDataExportService(
	logger *slog.Logger,
	runs runLister,
	summaries runSummariser,
	events repositories.RunEventRepository,
	objectives repositories.ObjectiveRepository,
	uploads uploadSearcher,
	quests GameAPIExporter,
	edits editLister,
	published publicationLister,
	origins originLister,
	uploadsDir string,
) *DataExportService {
	return &DataExportService{
		logger: logger, runs: runs, summaries: summaries, events: events,
		objectives: objectives, uploads: uploads, quests: quests, edits: edits, published: published,
		origins: origins, uploadsDir: uploadsDir,
	}
}

// DataExport is a download whose rows have been read and are ready to write.
type DataExport struct {
	logger     *slog.Logger
	uploadsDir string
	runs       [][]string
	events     [][]string
	quest      []byte
	versions   []publishedVersion
	origins    [][]string
	images     []*models.Upload
}

// Prepare reads everything from the database first, so a failure is reported
// before any of the file has been sent.
func (s *DataExportService) Prepare(ctx context.Context, questID string, parts DataExportParts) (*DataExport, error) {
	if parts == (DataExportParts{}) {
		return nil, ErrNothingToExport
	}
	export := &DataExport{logger: s.logger, uploadsDir: s.uploadsDir}

	var events []models.RunEvent
	var err error
	if parts.Runs || parts.Events {
		events, err = s.events.ListByQuestSince(ctx, questID, time.Time{})
		if err != nil {
			return nil, fmt.Errorf("reading events: %w", err)
		}
	}
	var publications []models.QuestPublication
	if parts.Runs || parts.Quest {
		if publications, err = s.published.All(ctx, questID); err != nil {
			return nil, err
		}
	}
	if parts.Runs {
		if export.runs, err = s.runRows(ctx, questID, events, publications); err != nil {
			return nil, err
		}
	}
	if parts.Events {
		if export.events, err = s.eventRows(ctx, questID, events); err != nil {
			return nil, err
		}
	}
	if parts.Quest {
		if err = s.addQuest(ctx, export, questID, publications); err != nil {
			return nil, err
		}
	}
	if err = s.addImages(ctx, export, questID, parts.Images); err != nil {
		return nil, err
	}
	return export, nil
}

func (s *DataExportService) addImages(ctx context.Context, export *DataExport, questID string, wanted bool) error {
	if !wanted {
		return nil
	}
	var err error
	export.images, err = s.runUploads(ctx, questID)
	return err
}

// addQuest reads the quest as it is, as it was published, and what it copies.
func (s *DataExportService) addQuest(
	ctx context.Context, export *DataExport, questID string, publications []models.QuestPublication,
) error {
	var err error
	if export.quest, err = s.questJSON(ctx, questID); err != nil {
		return err
	}
	if export.versions, err = publishedVersions(publications); err != nil {
		return err
	}
	export.origins, err = s.originRows(ctx, questID)
	return err
}

func (s *DataExportService) runRows(
	ctx context.Context, questID string, events []models.RunEvent, publications []models.QuestPublication,
) ([][]string, error) {
	runs, err := s.runs.FindAll(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading runs: %w", err)
	}
	summaries, err := s.summaries.GetQuestRunSummaries(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("summarising runs: %w", err)
	}
	finished := map[string]time.Time{}
	for _, event := range events {
		if event.Type == models.EventRunCompleted {
			finished[event.RunCode] = event.CreatedAt
		}
	}

	rows := [][]string{{
		columnCode, "name", "started_at", "finished_at", columnPoints, "status", "objectives_done", "objectives_total",
		"versions",
	}}
	for _, run := range runs {
		summary := summaries[run.Code]
		rows = append(rows, []string{
			run.Code, spreadsheetSafe(run.Name), exportTime(run.StartedAt), exportTime(finished[run.Code]),
			strconv.Itoa(run.Points), string(summary.Status),
			strconv.Itoa(summary.Done), strconv.Itoa(summary.Total),
			versionsPlayed(run.Code, events, publications),
		})
	}
	return rows, nil
}

// originRows is nil for a quest that is not a copy, so no file is written.
func (s *DataExportService) originRows(ctx context.Context, questID string) ([][]string, error) {
	origins, err := s.origins.ByQuest(ctx, questID)
	if err != nil || len(origins) == 0 {
		return nil, err
	}
	rows := [][]string{{"kind", "id", "copied_from"}}
	for _, origin := range origins {
		rows = append(rows, []string{origin.Kind, origin.ID, origin.OriginID})
	}
	return rows, nil
}

func (s *DataExportService) eventRows(
	ctx context.Context, questID string, events []models.RunEvent,
) ([][]string, error) {
	names, err := s.objectiveNames(ctx, questID)
	if err != nil {
		return nil, err
	}

	rows := [][]string{{
		"time", "run_code", columnType, "objective_id", "objective_slug", "objective_title",
		"block_id", columnPoints, "data",
	}}
	for _, event := range events {
		objective := names[event.ObjectiveID]
		rows = append(rows, []string{
			exportTime(event.CreatedAt), event.RunCode, string(event.Type), event.ObjectiveID,
			objective.slug, spreadsheetSafe(objective.title), event.BlockID,
			strconv.Itoa(event.Points), string(event.Data),
		})
	}
	return rows, nil
}

type objectiveName struct{ slug, title string }

// objectiveNames covers objectives since removed, whose events are kept, from
// the copy History holds of each removal.
func (s *DataExportService) objectiveNames(ctx context.Context, questID string) (map[string]objectiveName, error) {
	edits, err := s.edits.List(ctx, questID, 0)
	if err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	names := map[string]objectiveName{}
	var add func(doc game.ObjectiveDoc)
	add = func(doc game.ObjectiveDoc) {
		// Newest first, so the first removal met is the last name it had.
		if _, seen := names[doc.ID]; !seen {
			names[doc.ID] = objectiveName{doc.Slug, doc.Title}
		}
		for _, child := range doc.Children {
			add(child)
		}
	}
	for _, edit := range edits {
		var changes []game.Change
		if err = json.Unmarshal(edit.Changes, &changes); err != nil {
			s.logger.WarnContext(ctx, "data export: unreadable history entry", "edit_id", edit.ID, "error", err)
			continue
		}
		for _, change := range changes {
			var doc game.ObjectiveDoc
			if change.Kind == game.ChangeObjectiveRemoved && json.Unmarshal(change.Snapshot, &doc) == nil {
				add(doc)
			}
		}
	}

	objectives, err := s.objectives.FindTreeByQuestID(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("reading objectives: %w", err)
	}
	for _, objective := range objectives {
		names[objective.ID] = objectiveName{objective.Slug, objective.Title}
	}
	return names, nil
}

func (s *DataExportService) questJSON(ctx context.Context, questID string) ([]byte, error) {
	doc, warnings, err := s.quests.ExportInstance(ctx, questID)
	if err != nil {
		return nil, fmt.Errorf("exporting quest: %w", err)
	}
	for _, warning := range warnings {
		s.logger.WarnContext(ctx, "data export: "+warning, columnQuestID, questID)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding quest: %w", err)
	}
	return data, nil
}

// runUploads leaves out the quest's own pictures, which carry no run code.
func (s *DataExportService) runUploads(ctx context.Context, questID string) ([]*models.Upload, error) {
	all, err := s.uploads.SearchByCriteria(ctx, map[string]string{columnQuestID: questID})
	if err != nil {
		return nil, fmt.Errorf("reading uploads: %w", err)
	}
	return slices.DeleteFunc(all, func(u *models.Upload) bool { return u.RunCode == "" }), nil
}

// versionsPlayed numbers the publications that were live when a run did
// something, oldest first. Events from before the first publication have none.
func versionsPlayed(code string, events []models.RunEvent, publications []models.QuestPublication) string {
	played := map[int]bool{}
	for _, event := range events {
		if event.RunCode != code {
			continue
		}
		// The number of publications made by then is the number of the one live.
		version, _ := slices.BinarySearchFunc(publications, event.CreatedAt,
			func(p models.QuestPublication, at time.Time) int {
				if p.CreatedAt.After(at) {
					return 1
				}
				return -1
			})
		if version > 0 {
			played[version] = true
		}
	}
	numbers := make([]string, 0, len(played))
	for _, version := range slices.Sorted(maps.Keys(played)) {
		numbers = append(numbers, strconv.Itoa(version))
	}
	return strings.Join(numbers, " ")
}

type publishedVersion struct {
	row []string
	doc []byte
}

func publishedVersions(publications []models.QuestPublication) ([]publishedVersion, error) {
	versions := make([]publishedVersion, len(publications))
	for i, publication := range publications {
		reader, err := gzip.NewReader(bytes.NewReader(publication.Doc))
		if err != nil {
			return nil, fmt.Errorf("reading version %d: %w", i+1, err)
		}
		packed, err := io.ReadAll(reader)
		if err != nil {
			return nil, fmt.Errorf("reading version %d: %w", i+1, err)
		}
		var doc bytes.Buffer
		if err = json.Indent(&doc, packed, "", "  "); err != nil {
			return nil, fmt.Errorf("reading version %d: %w", i+1, err)
		}
		versions[i] = publishedVersion{
			row: []string{
				strconv.Itoa(i + 1), exportTime(publication.CreatedAt),
				strconv.FormatBool(publication.Open), spreadsheetSafe(publication.Reason),
			},
			doc: doc.Bytes(),
		}
	}
	return versions, nil
}

func (e *DataExport) writeVersions(archive *zip.Writer) error {
	if len(e.versions) == 0 {
		return nil
	}
	rows := [][]string{{"version", "published_at", "quest_open", "reason"}}
	for i, version := range e.versions {
		rows = append(rows, version.row)
		file, err := createEntry(archive, fmt.Sprintf("versions/%d.json", i+1))
		if err != nil {
			return err
		}
		if _, err = file.Write(version.doc); err != nil {
			return fmt.Errorf("writing version %d: %w", i+1, err)
		}
	}
	file, err := createEntry(archive, "versions.csv")
	if err != nil {
		return err
	}
	if err = csv.NewWriter(file).WriteAll(rows); err != nil {
		return fmt.Errorf("writing versions.csv: %w", err)
	}
	return nil
}

// Write sends the zip. After an error the archive is left unfinished, so that a
// partial download cannot open as though it were complete.
func (e *DataExport) Write(ctx context.Context, w io.Writer) error {
	archive := zip.NewWriter(w)

	for _, table := range []struct {
		name string
		rows [][]string
	}{{"runs.csv", e.runs}, {"events.csv", e.events}, {"origins.csv", e.origins}} {
		if table.rows == nil {
			continue
		}
		file, err := createEntry(archive, table.name)
		if err != nil {
			return err
		}
		if err = csv.NewWriter(file).WriteAll(table.rows); err != nil {
			return fmt.Errorf("writing %s: %w", table.name, err)
		}
	}
	if e.quest != nil {
		file, err := createEntry(archive, "quest.json")
		if err != nil {
			return err
		}
		if _, err = file.Write(e.quest); err != nil {
			return fmt.Errorf("writing quest.json: %w", err)
		}
	}
	if err := e.writeVersions(archive); err != nil {
		return err
	}
	if err := e.writeImages(ctx, archive); err != nil {
		return err
	}
	return archive.Close()
}

func (e *DataExport) writeImages(ctx context.Context, archive *zip.Writer) error {
	var missing []string
	for _, upload := range e.images {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := fmt.Sprintf("images/%s_%s_%s%s",
			upload.RunCode, upload.BlockID, upload.ID, path.Ext(upload.OriginalURL))
		filePath, ok := uploadFilePath(e.uploadsDir, upload.OriginalURL)
		if !ok {
			missing = append(missing, name+"\t"+upload.OriginalURL)
			continue
		}
		err := addFile(archive, name, filePath, upload.Timestamp)
		if errors.Is(err, fs.ErrNotExist) {
			e.logger.WarnContext(ctx, "data export: upload file is missing", "upload_id", upload.ID)
			missing = append(missing, name+"\t"+upload.OriginalURL)
			continue
		}
		if err != nil {
			return fmt.Errorf("adding %s: %w", name, err)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	file, err := createEntry(archive, "missing.txt")
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, strings.Join(missing, "\n")+"\n")
	return err
}

// createEntry dates the entry, which a zip otherwise shows as 1980.
func createEntry(archive *zip.Writer, name string) (io.Writer, error) {
	return archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
}

// addFile stores without compressing, as photos and video are compressed already.
func addFile(archive *zip.Writer, name, filePath string, modified time.Time) error {
	source, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()

	if modified.IsZero() {
		modified = time.Now()
	}
	file, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: modified})
	if err != nil {
		return err
	}
	_, err = io.Copy(file, source)
	return err
}

func exportTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// spreadsheetSafe stops text a person typed from being run as a formula when the
// file is opened in a spreadsheet.
func spreadsheetSafe(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}
