package filingassistant

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const checkColumns = `id::text, kind, task_id::text, revision, object_index, resource_version,
	input_digest, result_digest, COALESCE(report::text, ''), skip_items::text, created_at`

type checkScanner interface {
	Scan(dest ...any) error
}

func decodeDigest(value string) ([]byte, error) {
	digest, err := hex.DecodeString(value)
	if err != nil || len(digest) != 32 {
		return nil, errors.New("invalid digest")
	}
	return digest, nil
}

func scanCheck(scanner checkScanner) (storedCheck, error) {
	var check storedCheck
	var inputDigest, resultDigest []byte
	var reportText, skipText string
	if err := scanner.Scan(&check.ID, &check.Kind, &check.TaskID, &check.Revision, &check.ObjectIndex,
		&check.ResourceVersion, &inputDigest, &resultDigest, &reportText, &skipText, &check.CreatedAt); err != nil {
		return storedCheck{}, err
	}
	check.InputDigest = digestHex(inputDigest)
	check.ResultDigest = digestHex(resultDigest)
	if reportText != "" {
		var report preflightReport
		if err := json.Unmarshal([]byte(reportText), &report); err != nil {
			return storedCheck{}, err
		}
		check.Report = &report
	}
	if skipText != "" && skipText != "null" {
		if err := json.Unmarshal([]byte(skipText), &check.SkipItems); err != nil {
			return storedCheck{}, err
		}
	}
	if check.SkipItems == nil {
		check.SkipItems = []skipItem{}
	}
	return check, nil
}

func (s *postgresStore) createCheck(ctx context.Context, unitID, ownerID string, record storedCheck) (storedCheck, error) {
	inputDigest, err := decodeDigest(record.InputDigest)
	if err != nil {
		return storedCheck{}, err
	}
	resultDigest, err := decodeDigest(record.ResultDigest)
	if err != nil {
		return storedCheck{}, err
	}
	var reportText any
	if record.Kind == checkKindPreflight {
		if record.Report == nil {
			return storedCheck{}, errors.New("missing preflight report")
		}
		encoded, err := json.Marshal(record.Report)
		if err != nil {
			return storedCheck{}, err
		}
		reportText = string(encoded)
	}
	skipped := record.SkipItems
	if skipped == nil {
		skipped = []skipItem{}
	}
	encodedSkipped, err := json.Marshal(skipped)
	if err != nil {
		return storedCheck{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storedCheck{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, record.TaskID, unitID, ownerID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedCheck{}, errNotFound
	}
	if err != nil {
		return storedCheck{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return storedCheck{}, err
	}
	var createdAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO filing_task_checks
		(task_id, unit_id, owner_user_id, revision, object_index, kind, resource_version, input_digest, result_digest, report, skip_items)
		VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb) RETURNING id::text, created_at`,
		record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.Kind, record.ResourceVersion,
		inputDigest, resultDigest, reportText, string(encodedSkipped)).Scan(&record.ID, &createdAt)
	if err != nil {
		return storedCheck{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return storedCheck{}, err
	}
	record.CreatedAt = createdAt
	if record.SkipItems == nil {
		record.SkipItems = []skipItem{}
	}
	return record, nil
}

func (s *postgresStore) getCheck(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedCheck, error) {
	check, err := scanCheck(s.pool.QueryRow(ctx, `SELECT `+checkColumns+` FROM filing_task_checks`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, checkID, taskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedCheck{}, errNotFound
	}
	if err != nil {
		return storedCheck{}, err
	}
	return check, nil
}

func (s *postgresStore) latestPreflight(ctx context.Context, unitID, ownerID, taskID string, revision int64, objectIndex int, resourceVersion string) (storedCheck, bool, error) {
	check, err := scanCheck(s.pool.QueryRow(ctx, `SELECT `+checkColumns+` FROM filing_task_checks`+
		` WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND revision=$4 AND object_index=$5`+
		` AND resource_version=$6 AND kind='preflight' ORDER BY created_at DESC, id DESC LIMIT 1`, taskID, unitID, ownerID, revision, objectIndex, resourceVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedCheck{}, false, nil
	}
	if err != nil {
		return storedCheck{}, false, err
	}
	return check, true, nil
}
