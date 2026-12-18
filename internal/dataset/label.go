package dataset

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/privacy"
)

type label struct {
	Version   int    `json:"version"`
	Verdict   string `json:"verdict"`
	Reason    string `json:"reason"`
	Notes     string `json:"notes"`
	Selected  []int  `json:"selected"`
	Approved  bool   `json:"approved"`
	SameBasis bool   `json:"sameBasis"`
}
type event struct {
	label
	Actor string    `json:"-"`
	At    time.Time `json:"at"`
}
type task struct {
	Prediction *prediction `json:"prediction,omitempty"`
	Feedback   []feedback  `json:"feedback,omitempty"`
	ID         string      `json:"id"`
	Batch      string      `json:"batch"`
	Kind       string      `json:"kind"`
	Partition  string      `json:"partition"`
	Stage      string      `json:"stage"`
	Version    int         `json:"version"`
	Item       candidate   `json:"item"`
	History    []event     `json:"history"`
	RequireAll bool        `json:"requireAll"`
	CanLabel   bool        `json:"canLabel"`
	Locked     bool        `json:"locked"`
}

// readTask 串行核对版本和批次许可，盲审在服务端隐藏机器判词、来源意见和其他人的首审。
func readTask(ctx context.Context, tx pgx.Tx, id, actor string, write bool) (task, error) {
	var t task
	var payload string
	sql := `SELECT t.id::text,b.id::text,t.kind,b.partition,t.stage,t.version,t.payload
 FROM dataset_tasks t JOIN dataset_batches b ON t.batch_id=b.id WHERE t.id=$1 AND b.revoked_at IS NULL`
	if write {
		sql += " FOR UPDATE OF b,t"
	}
	err := tx.QueryRow(ctx, sql, id).Scan(&t.ID, &t.Batch, &t.Kind, &t.Partition, &t.Stage, &t.Version, &payload)
	if err == nil {
		err = openCandidate(ctx, payload, &t.Item)
	}
	if err != nil {
		return t, err
	}
	rows, err := tx.Query(ctx, `SELECT actor_id::text,version,verdict,reason,notes,selected,approved,same_basis,created_at
 FROM dataset_labels WHERE task_id=$1 ORDER BY version DESC`, id)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	t.History = []event{}
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.Actor, &e.Version, &e.Verdict, &e.Reason, &e.Notes, &e.Selected, &e.Approved, &e.SameBasis, &e.At); err != nil {
			return t, err
		}
		if e.Notes, err = privacy.OpenText(ctx, "dataset.label", e.Notes); err != nil {
			return t, err
		}
		t.History = append(t.History, e)
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	if t.Partition != "blind" && !write {
		if err = loadHints(ctx, tx, &t); err != nil {
			return t, err
		}
	}
	t.Item.Kind = t.Kind
	t.RequireAll = t.Kind == "appendix"
	lane := t.Item.lane("train")
	t.CanLabel = lane == "verify" || lane == "expert"
	if t.Partition == "blind" {
		if t.Stage == "second" || t.Stage == "arbitrate" {
			for _, e := range t.History {
				if e.Verdict == "reopen" {
					break
				}
				if actor == e.Actor {
					t.Locked = true
				}
			}
		}
		if !write {
			t.Kind = "blind"
			t.Item.Title = "独立核查当前证据"
			t.Item.Group, t.Item.Ref, t.Item.Digest = "", "", ""
			t.Item.Message, t.Item.Prior, t.Item.Outcome, t.Item.Rule = "", "", "", ""
			if t.Stage == "second" || t.Stage == "open" || t.Locked {
				t.History = []event{}
			}
		}
	}
	return t, nil
}

// reasonChoices 是标注动作的固定说明，禁止从材料词语推导判定。
var reasonChoices = map[string][]string{
	"issue":   {"同一事实直接矛盾", "测评对象错位", "已核实遗漏", "不适用理由与事实冲突", "原文支持该问题", "报载结果与测评记录不一致"},
	"clear":   {"事实相容", "对象不同", "时点不同", "用途或角色不同", "反证排除该问题", "报载结果有证据支持"},
	"review":  {"疑点待核", "适用依据待确认", "需核对其他材料"},
	"missing": {"未取得必要证据", "对象未对齐", "范围未闭合", "未执行或失败"},
	"ocr":     {"原文识别有误", "来源定位错误"},
	"na":      {"不适用"},
	"reopen":  {"撤回重审"},
}

// validateLabel 只接受本任务真实存在的引文，缺口和未执行记录不得被手工提升成语义训练标签。
func validateLabel(t task, l *label) error {
	if l.Version != t.Version || t.Locked {
		return conflict
	}
	if l.SameBasis && (!l.Approved || t.Partition != "train" || !opposite(t.Kind, t.Item.Outcome, l.Verdict) || len(l.Selected) != len(t.Item.Evidence)) {
		return invalid
	}
	l.Notes = strings.TrimSpace(l.Notes)
	if !slices.Contains(reasonChoices[l.Verdict], l.Reason) || utf8.RuneCountInString(l.Notes) > 1000 || strings.ContainsRune(l.Notes, 0) {
		return invalid
	}
	if l.Verdict == "reopen" {
		if t.Version == 0 || t.Stage == "open" || t.Stage == "second" || t.Stage == "arbitrate" {
			return invalid
		}
		l.Selected = []int{}
		l.Approved = false
		return nil
	}
	if t.Stage == "ready" || t.Stage == "hold" {
		return conflict
	}
	slices.Sort(l.Selected)
	for i, n := range l.Selected {
		if n < 0 || n >= len(t.Item.Evidence) || i > 0 && l.Selected[i-1] == n {
			return invalid
		}
		e := t.Item.Evidence[n]
		if !usable(e) {
			return invalid
		}
	}
	if l.Selected == nil {
		l.Selected = []int{}
	}
	if l.Verdict == "issue" || l.Verdict == "clear" {
		if len(l.Selected) == 0 || !t.CanLabel || (t.Kind == "appendix" && len(l.Selected) != len(t.Item.Evidence)) {
			return invalid
		}
		if l.Reason == "同一事实直接矛盾" {
			quotes := map[string]bool{}
			for _, n := range l.Selected {
				quotes[t.Item.Evidence[n].Quote] = true
			}
			if len(quotes) < 2 {
				return invalid
			}
		}
	} else {
		l.Approved = false
	}
	return nil
}

// usable 校验引文确有定位信息，不把机器生成摘要作为证据。
func usable(e evidence) bool {
	if strings.TrimSpace(e.Quote) == "" || (e.Status != "" && e.Status != "verified" && e.Status != "OK") {
		return false
	}
	for _, p := range e.Pages {
		if p < 1 {
			return false
		}
	}
	return len(e.Pages) > 0 || (strings.TrimSpace(e.Attachment) != "" && strings.TrimSpace(e.Location) != "")
}

// nextStage 冻结独立双审的分歧，只有不同人员可以二审和仲裁。
func nextStage(t task, l label) string {
	if l.Verdict == "reopen" {
		return "open"
	}
	if t.Partition == "blind" {
		if t.Stage == "open" {
			return "second"
		}
		if t.Stage == "second" {
			first := t.History[0]
			if first.Verdict != l.Verdict || first.Reason != l.Reason || first.Approved != l.Approved || !slices.Equal(first.Selected, l.Selected) {
				return "arbitrate"
			}
		}
	}
	if l.Approved {
		return "ready"
	}
	return "hold"
}

// annotate 追加意见并推进版本，不回写业务审核状态。
func annotate(ctx context.Context, tx pgx.Tx, id, actor string, l label) (string, error) {
	t, err := readTask(ctx, tx, id, actor, true)
	if err != nil {
		return "", err
	}
	if err = validateLabel(t, &l); err != nil {
		return "", err
	}
	stage := nextStage(t, l)
	note, err := privacy.SealText(ctx, "dataset.label", l.Notes)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO dataset_labels(task_id,actor_id,version,verdict,reason,notes,selected,approved,same_basis)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, actor, t.Version+1, l.Verdict, l.Reason, note, l.Selected, l.Approved, l.SameBasis)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `UPDATE dataset_tasks SET version=version+1,stage=$2 WHERE id=$1`, id, stage)
	return stage, err
}
