package precheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"grade-business/internal/filingaudit"
)

// ReviewerFiles 仅允许读取本案的原件流和在授权范围内查到的名录。
type ReviewerFiles interface {
	OpenReviewFile(context.Context, string, Material) (io.ReadCloser, error)
	FilingAuditDirectory(context.Context, string, []filingaudit.Document) (map[string]filingaudit.DirectoryAuditRecord, error)
}

type independentReviewer struct {
	path, token string
	files       ReviewerFiles
	client      *http.Client
	activated   atomic.Bool
}
type reviewerRoute struct{ base, revision string }
type reviewerFile struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"-"`
}

const reviewerProfile = "comprehensive"

type reviewerManifest struct {
	ReviewProfile   string                                      `json:"reviewProfile"`
	Attachments     []reviewerFile                              `json:"attachments"`
	Unit            filingaudit.Unit                            `json:"unit"`
	Directory       map[string]filingaudit.DirectoryAuditRecord `json:"directory,omitempty"`
	Level           int                                         `json:"level"`
	AuthorizeText   bool                                        `json:"authorizeText"`
	AuthorizeImages bool                                        `json:"authorizeImages"`
}
type reviewerDetail struct{ Status string }
type reviewerReply struct {
	Comprehensive *reviewerDetail
	Mode          string
	Checks        []filingaudit.Result
	Issues        []filingaudit.Issue
	Coverage      *filingaudit.Coverage
	IndustryType  string
	Calls         int
	Usage         []filingaudit.Usage
}

var routeLine = regexp.MustCompile(`^([a-f0-9]{40}) (1[89]44[67])\n?$`)
var errReviewerRoute = errors.New("备案审核服务路由无效，请检查已发布的审核服务")

// WithReviewer 用途 启用平台受控的本机审核服务，禁止通过代理或重定向转发原件。
// 参数 path 为服务端只读路由文件，token 为后端调用密钥，files 为授权材料来源。
// 返回值 配置或路由错误，成功返回空。
func (s *Service) WithReviewer(path, token string, files ReviewerFiles) error {
	if !filepath.IsAbs(path) || len(strings.TrimSpace(token)) < 32 || strings.ContainsAny(token, "\r\n") || files == nil {
		return errors.New("请检查独立备案审核服务的路由文件与凭据")
	}
	client := &http.Client{
		Timeout: 11 * time.Minute,
		// 独立服务只接收两个并行批次，其他请求在本机等待，不改变平台队列并发。
		Transport:     &http.Transport{MaxConnsPerHost: 2},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	r := &independentReviewer{path: path, token: token, files: files, client: client}
	if _, err := r.route(); err != nil {
		return err
	}
	s.reviewer = r
	return nil
}

// route 用途 每次读取原子切换后的版本与本机端口，首次部署前保留内置路径。
// 参数 无。
// 返回值 空路由表示未启用，曾生效的路由丢失、损坏或越界均中止审核。
func (r *independentReviewer) route() (reviewerRoute, error) {
	if r == nil {
		return reviewerRoute{}, nil
	}
	raw, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) && !r.activated.Load() {
		if dir, e := os.Stat(filepath.Dir(r.path)); e == nil && dir.IsDir() {
			return reviewerRoute{}, nil
		}
	}
	match := routeLine.FindSubmatch(raw)
	if err != nil || match == nil {
		return reviewerRoute{}, errReviewerRoute
	}
	r.activated.Store(true)
	return reviewerRoute{base: "http://127.0.0.1:" + string(match[2]), revision: string(match[1])}, nil
}

// auditProfile 用途 区分各审核引擎的终审快照，平台材料预提取仍使用原解析器档案。
// 参数 无。
// 返回值 当前审核版本，异常状态不能命中旧版本。
func (s *Service) auditProfile() string {
	route, err := s.reviewer.route()
	if err != nil {
		return "reviewer-unavailable"
	}
	return route.profile(s.profile())
}

// profile 用途 以执行时锁定的版本标记结果，避免切换后旧请求记到新引擎。
// 参数 local 为平台原有规则和模型档案。
// 返回值 同版本可复用的发布身份。
func (route reviewerRoute) profile(local string) string {
	if route.revision == "" {
		return local
	}
	return "reviewer-v1:" + reviewerProfile + ":" + route.revision + ":" + local
}

// audit 用途 拼接只读附件流，请求一次审核，避免整案驻留内存或重发计费请求。
// 参数 ctx 控制请求取消，route 锁定版本，id 限定案件，in 提供授权和原件清单。
// 返回值 已核验的完整审核快照或错误。
func (r *independentReviewer) audit(ctx context.Context, route reviewerRoute, id string, in reviewerManifest) (reviewerReply, error) {
	var empty reviewerReply
	in.ReviewProfile = reviewerProfile
	manifest, err := json.Marshal(in)
	if err != nil || len(manifest) > 256<<10 || len(in.Attachments) == 0 || len(in.Attachments) > 32 {
		return empty, errors.New("审核文件或清单超出限制")
	}
	var header bytes.Buffer
	writer := multipart.NewWriter(&header)
	if err := writer.WriteField("manifest", string(manifest)); err != nil {
		return empty, err
	}
	var readers []io.Reader
	for _, item := range in.Attachments {
		if item.ID == "" || item.Name == "" || strings.ContainsAny(item.ID+item.Name, "\r\n\x00/\\") {
			return empty, errors.New("原件标识或文件名无效")
		}
		file, err := r.files.OpenReviewFile(ctx, id, Material{ID: item.ID, Kind: item.Kind, FileName: item.Name})
		if err != nil {
			return empty, err
		}
		defer file.Close()
		if _, err := writer.CreateFormFile(item.ID, item.Name); err != nil {
			return empty, err
		}
		readers = append(readers, bytes.NewReader(bytes.Clone(header.Bytes())), file)
		header.Reset()
	}
	if err := writer.Close(); err != nil {
		return empty, err
	}
	body := io.MultiReader(append(readers, &header)...)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, route.base+"/v1/audits", body)
	if err != nil {
		return empty, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("X-Reviewer-Revision", route.revision)
	res, err := r.client.Do(req)
	if err != nil {
		return empty, errors.New("独立审核服务请求未完成")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return empty, fmt.Errorf("独立审核服务返回 HTTP %d", res.StatusCode)
	}
	if res.Header.Get("X-Reviewer-Revision") != route.revision {
		return empty, errReviewerRoute
	}
	return readReviewerReply(res.Body, in.AuthorizeText)
}

// readReviewerReply 用途 只接受与授权一致且具有完整规则目录和覆盖状态的响应。
// 参数 body 为受限响应流，authorized 表示允许外发模型。
// 返回值 审核快照或不含原件与凭据的错误。
func readReviewerReply(body io.Reader, authorized bool) (reviewerReply, error) {
	const limit = 64 << 20
	reader := &io.LimitedReader{R: body, N: limit + 1}
	dec := json.NewDecoder(reader)
	var out reviewerReply

	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || reader.N == 0 {
		return reviewerReply{}, errors.New("独立审核服务响应无效")
	}
	return out.validated(authorized)
}

// validated 用途 拒绝缺少规则、覆盖或授权信息的回执，缓存和实时请求共用同一校验。
// 参数 authorized 表示本批次是否明确授权外部文本模型。
// 返回值 通过校验的回执，或回执缺失、授权不符的错误。
func (out reviewerReply) validated(authorized bool) (reviewerReply, error) {
	invalid := errors.New("独立审核服务回执不完整或与授权不符")
	if out.Comprehensive == nil || out.Comprehensive.Status == "" || out.Coverage == nil || out.Coverage.Status == "" || len(out.Usage) != out.Calls ||
		(!authorized && (out.Mode != "local" || out.Calls != 0)) ||
		(authorized && out.Mode != "model" && out.Mode != "partial") {
		return reviewerReply{}, invalid
	}
	rules := filingaudit.Rules()
	if len(out.Checks) != len(rules) {
		return reviewerReply{}, invalid
	}
	seen := make(map[string]bool, len(rules))
	for _, item := range out.Checks {
		seen[item.RuleID] = item.Status != ""
	}
	for _, rule := range rules {
		if !seen[rule.ID] {
			return reviewerReply{}, invalid
		}
	}
	return out, nil
}
