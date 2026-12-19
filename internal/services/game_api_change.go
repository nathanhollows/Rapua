package services

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nathanhollows/Rapua/v8/game"
)

// GameChange is what a caller wants a game to become: the whole document, or
// edits to the one it has. Edits leave the rest alone, so they cannot put back
// something a person changed after the caller last read it. A plan still holds
// only for the content it was made on: any edit since, even to another part of
// the game, means planning again.
type GameChange struct {
	Document *game.GameDoc
	Edits    []game.Edit
}

// DecodeGameEdits reads edits sent by a script, refusing fields an edit does
// not have.
func DecodeGameEdits(raw []byte) ([]game.Edit, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var edits []game.Edit
	if err := decoder.Decode(&edits); err != nil {
		return nil, newInvalidDocumentError([]game.LintDiag{
			{Path: "edits", Code: "INVALID_EDIT", Message: err.Error()},
		})
	}
	return edits, nil
}

func (c GameChange) check() error {
	if (c.Document == nil) == (len(c.Edits) == 0) {
		return ErrAPIOneChange
	}
	return nil
}

// hash covers what was sent, parsed, so a client that re-encodes the same
// change still matches its plan.
func (c GameChange) hash() (string, error) {
	if c.Document != nil {
		return HashGameDoc(c.Document)
	}
	raw, err := json.Marshal(c.Edits)
	if err != nil {
		return "", fmt.Errorf("encoding edits: %w", err)
	}
	sum := sha256.Sum256(append([]byte("edits:"), raw...))
	return hex.EncodeToString(sum[:]), nil
}

// result is the document the change asks for. It never alters current or what
// the caller sent.
func (c GameChange) result(current *game.GameDoc) (*game.GameDoc, error) {
	if c.Document != nil {
		return cloneGameDoc(c.Document)
	}
	doc, err := cloneGameDoc(current)
	if err != nil {
		return nil, err
	}
	err = game.ApplyEdits(doc, c.Edits)
	var refused *game.EditError
	if errors.As(err, &refused) {
		return nil, newInvalidDocumentError([]game.LintDiag{{
			Path: fmt.Sprintf("edits[%d]", refused.Index), Code: "INVALID_EDIT", Message: refused.Err.Error(),
		}})
	}
	if err != nil {
		return nil, err
	}
	// Copied again so values the edits hold are not shared with the result.
	return cloneGameDoc(doc)
}
