package precheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"grade-business/internal/filingcontract"
)

var errReviewerUnavailable = errors.New("独立备案审核服务暂不可用")
var errReviewStream = errors.New("审核回执缺失或与授权不符")

// ReviewerFiles 仅允许从当前案件的已冻结材料读取原件及经授权的名录。
type ReviewerFiles interface {
	OpenReviewAttachment(context.Context, string, Material) (io.ReadCloser, error)
	FilingAuditDirectory(context.Context, string) (map[string]filingcontract.DirectoryAuditRecord, error)
}

type reviewerProfile struct {
	Revision      string
	Profile       string
	TextEnabled   bool
	ImagesEnabled bool
	PDFEnabled    bool `json:"pdfEnabled"`
}

type reviewerRoute struct{ base, revision string }

var routeLine = regexp.MustCompile(`^([a-f0-9]{40}) (1[89]44[67])\n?$`)

type independentReviewer struct {
	path        string
	inspected   atomic.Int64
	base, token string
	files       ReviewerFiles
	client      *http.Client
	current     atomic.Pointer[reviewerProfile]
}

type reviewerFile struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Material Material `json:"-"`
}
type reviewerManifest struct {
	ReviewProfile   string                                         `json:"reviewProfile,omitempty"`
	ResumeKey       string                                         `json:"resumeKey,omitempty"`
	Level           int                                            `json:"level,omitempty"`
	Attachments     []reviewerFile                                 `json:"attachments"`
	Unit            *filingcontract.Unit                           `json:"unit,omitempty"`
	Directory       map[string]filingcontract.DirectoryAuditRecord `json:"directory,omitempty"`
	AuthorizePDF    bool                                           `json:"authorizePDF,omitempty"`
	AuthorizeOCR    bool                                           `json:"authorizeOCR,omitempty"`
	AuthorizeText   bool                                           `json:"authorizeText,omitempty"`
	AuthorizeImages bool                                           `json:"authorizeImages,omitempty"`
	VisualRecheck   *filingcontract.VisualRecheckTarget            `json:"visualRecheck,omitempty"`
}
type previousReview struct {
	IndustryType string                   `json:"industryType,omitempty"`
	Checks       []filingcontract.Result  `json:"checks,omitempty"`
	Issues       []filingcontract.Issue   `json:"issues,omitempty"`
	Coverage     *filingcontract.Coverage `json:"coverage,omitempty"`
}
type reviewerReply struct {
	TimedOut, SavedProgress bool
	previousReview
	Mode                           string
	Retryable                      bool
	Calls                          int
	Usage                          []filingcontract.Usage
	Comprehensive                  *filingcontract.ComprehensiveReview
	VisualResolved, VisualCompared bool
}
type reviewerEvent struct {
	Retained        *reviewerReply
	Version         int
	Type, Stage     string
	Total           int
	Materials       []filingcontract.MaterialReview
	Coverage        *filingcontract.Coverage
	ConfirmedIssues []filingcontract.Issue
	Usage           *filingcontract.Usage
	Content         *filingcontract.ModelCallContent
	CatalogFailure  *filingcontract.CatalogFailure
	Result          *reviewerReply
}

// WithReviewer 用途 只允许平台通过部署指定的独立审核服务处理备案，禁止代理或重定向转发原件。
// 参数 base 为受控地址，token 为服务间凭据，files 为受案件权限保护的读取器。
// 返回值 地址、凭据或读取器无效时返回配置错误。
func (s *Service) WithReviewer(base, token string, files ReviewerFiles) error {
	s.reviewerRequired = true
	if base == "" && token == "" {
		s.reviewer = nil
		return nil
	}
	if files == nil {
		return errReviewerUnavailable
	}
	r, err := newReviewer(base, token)
	if err != nil {
		return err
	}
	r.files = files
	s.reviewer = r
	return nil
}

// CheckReviewer 用途 部署前核实独立服务身份、版本及语义模型能力，不发起模型请求。
// 参数 ctx 限制探测时间，base 为服务地址，token 为服务间凭据。
// 返回值 服务不可达、认证失败或模型未配置时返回错误。
func CheckReviewer(ctx context.Context, base, token string) error {
	r, err := newReviewer(base, token)
	if err != nil {
		return err
	}
	defer r.client.CloseIdleConnections()
	p, err := r.inspect(ctx)
	if err != nil {
		return err
	}
	if !p.TextEnabled {
		return errors.New("独立审核服务未启用文本模型")
	}
	return nil
}

// newReviewer 用途 为审核与发布探针共用固定端点、凭据及超时限制。
// 参数 base 为受控的服务根地址，token 为内部凭据。
// 返回值 严禁重定向的客户端或配置错误。
func newReviewer(base, token string) (*independentReviewer, error) {
	path := ""
	if filepath.IsAbs(base) {
		path = base
		base = "http://127.0.0.1"
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		(u.Path != "" && u.Path != "/") || len(strings.TrimSpace(token)) < 32 || strings.ContainsAny(token, "\r\n") {
		return nil, errReviewerUnavailable
	}
	host := u.Hostname()
	if u.Scheme != "https" && !(u.Scheme == "http" && (net.ParseIP(host).IsLoopback() || host == "localhost" || u.Host == "reviewer:18446")) {
		return nil, errors.New("独立审核服务跨主机访问须使用 HTTPS")
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 60 * time.Second, MaxConnsPerHost: 8,
	}, Timeout: 31 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &independentReviewer{path: path, base: strings.TrimSuffix(base, "/"), token: token, client: client}, nil
}

// route 用途 每次从只读发布目录读取当前版本和回环端口，空路由或损坏时禁止外送。
// 参数 无。
// 返回值 静态地址或受信发布目标，未就绪时返回服务错误。
func (r *independentReviewer) route() (reviewerRoute, error) {
	if r.path == "" {
		return reviewerRoute{base: r.base}, nil
	}
	raw, err := os.ReadFile(r.path)
	match := routeLine.FindSubmatch(raw)
	if err != nil || match == nil {
		return reviewerRoute{}, errReviewerUnavailable
	}
	return reviewerRoute{base: "http://127.0.0.1:" + string(match[2]), revision: string(match[1])}, nil
}

// refresh 用途 发现发布切换后更新快照版本，暂时离线时保留历史查询。
// 参数 ctx 为读取批次的上下文。
// 返回值 无，启动新审始终强制实时探测。
func (r *independentReviewer) refresh(ctx context.Context) {
	p := r.current.Load()
	route, err := r.route()
	if err != nil {
		return
	}
	now := time.Now().Unix()
	prev := r.inspected.Load()
	if prev+30 > now && (p == nil || route.revision == "" || route.revision == p.Revision) {
		return
	}
	if r.inspected.CompareAndSwap(prev, now) {
		_, _ = r.inspect(ctx)
	}
}

// inspect 用途 在领取和发起前核实审核版本、配置和支持的处理方式。
// 参数 ctx 控制本次探测的时限。
// 返回值 服务档案，版本缺失或服务不可用时拒绝启动新审。
func (r *independentReviewer) inspect(ctx context.Context) (reviewerProfile, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	route, err := r.route()
	if err != nil {
		return reviewerProfile{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", route.base+"/v1/profile", nil)
	if err != nil {
		return reviewerProfile{}, errReviewerUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if route.revision != "" {
		req.Header.Set("X-Reviewer-Revision", route.revision)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return reviewerProfile{}, errReviewerUnavailable
	}
	defer resp.Body.Close()
	var p reviewerProfile
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&p) != nil || p.Revision == "" || p.Profile == "" || route.revision != "" && (p.Revision != route.revision || resp.Header.Get("X-Reviewer-Revision") != route.revision) {
		return p, errReviewerUnavailable
	}
	r.inspected.Store(time.Now().Unix())
	r.current.Store(&p)
	return p, nil
}

// pdfCandidate 用途 判断直传原件或待解包主材料是否可交给 PDF 解析服务。
// 参数 file 为平台筛选后的单件送审材料。
// 返回值 仅主材料 PDF、合订件 PDF 和备案 ZIP 返回真。
func pdfCandidate(file reviewerFile) bool {
	ext := strings.ToLower(filepath.Ext(file.Material.FileName))
	switch file.Kind {
	case "filing_package":
		return ext == ".zip"
	case "filing_form", "classification_report", "filing_document":
		return ext == ".pdf"
	}
	return false
}

// reviewerFiles 用途 仅选择备案审核支持的原始材料，压缩包整包发送一次。
// 参数 items 为平台冻结的附件清单。
// 返回值 保留原始身份的送审附件。
func reviewerFiles(items []Material) []reviewerFile {
	out := make([]reviewerFile, 0, len(items))
	for _, m := range items {
		switch m.Kind {
		case "filing_form", "classification_report", "filing_document", "filing_package", "expert_opinion", "authorization_letter":
		case "supporting":
			switch strings.ToLower(filepath.Ext(m.FileName)) {
			case ".doc", ".docx", ".pdf", ".xlsx":
			default:
				continue
			}
		default:
			continue
		}
		out = append(out, reviewerFile{m.ID, m.Kind, m})
	}
	return out
}

// upload 用途 流式传递审核清单、同案旧回执及原件，读取失败不发完整结束标志。
// 参数 ctx 控制取消，w 为分段表单，id 为办件编号，m 为本次清单，prior 为可选历史回执。
// 返回值 未能完成上传时的错误。
func (r *independentReviewer) upload(ctx context.Context, w *multipart.Writer, id string, m reviewerManifest, prior *previousReview) error {
	meta, err := json.Marshal(m)
	if err != nil || len(meta) > 256<<10 || len(m.Attachments) > 32 {
		return errReviewStream
	}
	if err = w.WriteField("manifest", string(meta)); err != nil {
		return err
	}
	if prior != nil {
		raw, err := json.Marshal(prior)
		if err != nil || len(raw) > 32<<20 {
			return errReviewStream
		}
		part, err := w.CreateFormFile("prior", "prior.json")
		if err != nil {
			return err
		}
		if _, err = part.Write(raw); err != nil {
			return err
		}
	}
	left, documents := int64(200<<20), int64(80<<20)
	for _, item := range m.Attachments {
		name := filepath.Base(item.Material.FileName)
		if name == "." || name == "" || item.ID == "" || strings.ContainsAny(name+item.ID, "\r\n\x00") {
			return errReviewStream
		}
		part, err := w.CreateFormFile(item.ID, name)
		if err != nil {
			return err
		}
		source, err := r.files.OpenReviewAttachment(ctx, id, item.Material)
		if err != nil {
			return err
		}
		limit := left
		if item.Kind != "filing_package" {
			limit = min(limit, documents, 20<<20)
		}
		n, readErr := io.Copy(part, io.LimitReader(source, limit+1))
		closeErr := source.Close()
		if readErr != nil || closeErr != nil || n > limit || n == 0 {
			return errReviewStream
		}
		left -= n
		if item.Kind != "filing_package" {
			documents -= n
		}
	}
	return w.Close()
}

// send 用途 以唯一内部端点和明确版本发起受限的原件上传。
// 参数 ctx 控制取消，path 为固定接口，id 为办件，revision 为已确认版号，m 为清单，prior 为可选历史。
// 返回值 成功响应由调用方关闭，失败返回不含材料和凭据的错误。
func (r *independentReviewer) send(ctx context.Context, path, id, revision string, m reviewerManifest, prior *previousReview) (*http.Response, error) {
	route, err := r.route()
	if err != nil {
		return nil, err
	}
	if route.revision != "" {
		if revision != "" && revision != route.revision {
			return nil, inputSuperseded("审核服务路由版本已变化")
		}
		revision = route.revision
	}
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	req, err := http.NewRequestWithContext(ctx, "POST", route.base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Reviewer-Platform", "v1")
	if path == "/v1/audits" {
		req.Header.Set("Accept", "application/x-ndjson")
	}
	if revision != "" {
		req.Header.Set("X-Reviewer-Revision", revision)
	}
	go func() { writer.CloseWithError(r.upload(ctx, form, id, m, prior)) }()
	resp, err := r.client.Do(req)
	if err != nil {
		reader.Close()
		if errors.Is(err, errReviewStream) {
			return nil, errReviewStream
		}
		return nil, errReviewerUnavailable
	}
	if resp.StatusCode != 200 || revision != "" && resp.Header.Get("X-Reviewer-Revision") != revision {
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			return nil, errReviewerUnavailable
		}
		return nil, fmt.Errorf("%w (HTTP %d)", errReviewStream, resp.StatusCode)
	}
	return resp, nil
}

// ReviewDirectoryHistory 用途 仅向独立服务提交已授权的同单位历史原件，获取已校验对象编号。
// 参数 ctx 控制取消，id 为历史办件，items 为原件快照，code 为单位信用代码。
// 返回值 已核实编号、是否完整及读取或服务错误。
func (s *Service) ReviewDirectoryHistory(ctx context.Context, id string, items []Material, code string) ([]string, bool, error) {
	if s.reviewer == nil {
		return nil, false, errReviewerUnavailable
	}
	m := reviewerManifest{Unit: &filingcontract.Unit{Code: code}, Attachments: reviewerFiles(items)}
	resp, err := s.reviewer.send(ctx, "/v1/directory-history", id, "", m, nil)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	var out struct {
		ApprovedObjects []string
		Verified        bool
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil {
		return nil, false, errReviewStream
	}
	return out.ApprovedObjects, out.Verified, nil
}

// audit 用途 逐条接收阶段消息，只有完整且通过契约校验的唯一终态可发布。
// 参数 ctx 控制取消，id 为办件，revision 为服务版本，m 为清单，prior 为历史回执，on 为阶段写入函数。
// 返回值 已验收结果；中断、越权、缺项、重复终态和回调失败均返回错误。
func (r *independentReviewer) audit(ctx context.Context, id, revision string, m reviewerManifest, prior *previousReview, on func(reviewerEvent) error) (reviewerReply, error) {
	resp, err := r.send(ctx, "/v1/audits", id, revision, m, prior)
	if err != nil {
		return reviewerReply{}, err
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-ndjson") {
		return reviewerReply{}, errReviewStream
	}
	bounded := &io.LimitedReader{R: resp.Body, N: 128 << 20}
	dec := json.NewDecoder(bounded)
	var final *reviewerReply
	for {
		var e reviewerEvent
		err := dec.Decode(&e)
		if err == io.EOF && bounded.N > 0 && final != nil {
			if m.VisualRecheck != nil {
				if prior == nil || len(final.Checks) != len(prior.Checks) {
					return reviewerReply{}, errReviewStream
				}
				for i, old := range prior.Checks {
					if old.RuleID != final.Checks[i].RuleID {
						return reviewerReply{}, errReviewStream
					}
				}
			}
			return final.validate(m)
		}
		if err != nil && final == nil && bounded.N > 0 {
			return reviewerReply{}, errors.Join(errReviewStream, errReviewerUnavailable)
		}
		if err != nil || e.Version != 1 || final != nil {
			return reviewerReply{}, errReviewStream
		}
		switch e.Type {
		case "result":
			if e.Result == nil {
				return reviewerReply{}, errReviewStream
			}
			final = e.Result
			continue
		case "usage", "catalogFailure":
			if !m.AuthorizeText || e.Usage == nil || (!m.AuthorizeImages && e.Usage.Stage == "deepseek_vision") {
				return reviewerReply{}, errReviewStream
			}
		case "progress", "initial":
		case "error":
			if partial := e.Retained; partial != nil {
				if partial.Coverage != nil && partial.Coverage.Status == "partial" && partial.Mode == "partial" &&
					m.VisualRecheck == nil && !partial.VisualResolved && !partial.VisualCompared &&
					partial.Calls == 0 && len(partial.Usage) == 0 && partial.validRules() {
					return *partial, errReviewStream
				}
				return reviewerReply{}, errReviewStream
			}
			return reviewerReply{}, errReviewerUnavailable
		default:
			return reviewerReply{}, errReviewStream
		}
		if err := on(e); err != nil {
			return reviewerReply{}, err
		}
	}
}

// validate 用途 核实终态与本次授权、规则集合及覆盖范围相符。
// 参数 m 为同次发送的审核清单。
// 返回值 合规回执或不可发布的契约错误。
func (out reviewerReply) validate(m reviewerManifest) (reviewerReply, error) {
	if len(out.Checks) == 0 && out.pdfStopped(m) {
		return out, nil
	}
	if out.Coverage == nil || out.Coverage.Status == "" || out.Calls != len(out.Usage) ||
		(!m.AuthorizeText && (out.Mode != "local" || out.Calls != 0)) ||
		(m.AuthorizeText && out.Mode != "partial" && out.Mode != "model") {
		return reviewerReply{}, errReviewStream
	}
	if m.VisualRecheck == nil && (out.Comprehensive == nil || out.Comprehensive.Status == "") {
		return reviewerReply{}, errReviewStream
	}
	if m.VisualRecheck != nil {
		if len(out.Checks) == 0 {
			return reviewerReply{}, errReviewStream
		}
		return out, nil
	}
	if !out.validRules() {
		return reviewerReply{}, errReviewStream
	}
	return out, nil
}

// pdfStopped 用途 验证 PDF 全批未进入规则审核时的明确停止回执。
// 参数 m 为本批次实际发送的原件清单及许可。
// 返回值 仅在空检查数组、缺口及所有逐件回执都可核实时返回真。
func (out reviewerReply) pdfStopped(m reviewerManifest) bool {
	coverage := out.Coverage
	if !m.AuthorizePDF || m.VisualRecheck != nil || out.Checks == nil ||
		out.Mode != "partial" || out.Retryable || out.Calls != 0 || len(out.Usage) != 0 ||
		coverage == nil || coverage.Status != "partial" || len(coverage.Gaps) == 0 || len(coverage.PDFParses) == 0 {
		return false
	}
	ids := make(map[string]bool)
	for _, file := range m.Attachments {
		ids[file.ID] = pdfCandidate(file)
	}
	for _, receipt := range coverage.PDFParses {
		if !ids[receipt.AttachmentID] {
			return false
		}
		switch receipt.Status {
		case "rejected":
			if receipt.Code != "ZERO_CHECKBOX" || receipt.Page < 1 || receipt.Quote == "" {
				return false
			}
		case "failed", "parsed":
		default:
			return false
		}
	}
	return true
}

// validRules 用途 核对完整规则集合，防止未识别的部分回执成为可发布结果。
// 参数 无。
// 返回值 每项规定规则均有且仅有一次有效记录时为真。
func (out reviewerReply) validRules() bool {
	rules := filingcontract.Rules()
	if len(out.Checks) != len(rules) {
		return false
	}
	seen := map[string]bool{}
	for _, check := range out.Checks {
		seen[check.RuleID] = check.Status != ""
	}
	for _, rule := range rules {
		if !seen[rule.ID] {
			return false
		}
	}
	return true
}

// restoreTrace 用途 仅在旧记录缺失结构化字段时交给原协议的服务端恢复，离线仍可读已存摘要。
// 参数 ctx 控制限时，trace 为原有调用摘要，content 为同一调用的脱敏内容。
// 返回值 仅成功补齐对应调用的语义摘要时为真。
func (r *independentReviewer) restoreTrace(ctx context.Context, trace *filingcontract.ModelCallTrace, content *filingcontract.ModelCallContent) bool {
	if r == nil || content == nil || content.RequestTruncated || trace.SemanticBundle != "" || len(trace.PendingChecks) > 0 || len(trace.Returned) > 0 {
		return false
	}
	data, err := json.Marshal(struct {
		Trace   *filingcontract.ModelCallTrace
		Content *filingcontract.ModelCallContent
	}{trace, content})
	if err != nil || len(data) > 4<<20 {
		return false
	}
	route, err := r.route()
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "POST", route.base+"/v1/trace-restore", bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	if route.revision != "" {
		req.Header.Set("X-Reviewer-Revision", route.revision)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var restored filingcontract.ModelCallTrace
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&restored) != nil ||
		restored.CallID != trace.CallID || restored.SemanticBundle == "" {
		return false
	}
	*trace = restored
	return true
}
