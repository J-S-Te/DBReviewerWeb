package access

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"grade-business/internal/creditcode"
	"grade-business/internal/directory"
	"grade-business/internal/geoarea"
	"grade-business/internal/privacy"
)

const registrationRoot = "/api/v1/operator-registrations"
const registrationSubmitPattern = "POST " + authRoot + "/operator-registrations"
const registrationStatusPattern = registrationSubmitPattern + "/status"
const registrationAreasPattern = "GET " + authRoot + "/operator-registrations/areas"
const registrationListPattern = "GET " + registrationRoot
const registrationReviewPattern = "POST " + registrationRoot + "/{id}/review-actions"
const registrationPermission = "admin.sys.user.audit"
const registrationPhoneDomain = "operator_registrations.phone"

var (
	registrationPhone       = regexp.MustCompile(`^1[3-9][0-9]{9}$`)
	errRegistrationArea     = errors.New("所属辖区不在当前办理范围")
	errRegistrationConflict = errors.New("申请辖区与单位核定归属冲突")
	errRegistrationUnit     = errors.New("单位名录与申请不一致或不可用")
	errRegistrationAccount  = errors.New("单位已有账号")
	errRegistrationUsername = errors.New("登录账号已被使用")
	errRegistrationPending  = errors.New("已存在在审或已通过申请")
	errRegistrationReviewed = errors.New("申请已完成审核")
)

type registrationInput struct {
	UnitName    string  `json:"unitName"`
	CreditCode  string  `json:"creditCode"`
	ContactName string  `json:"contactName"`
	Phone       string  `json:"phone"`
	Username    string  `json:"username"`
	Password    string  `json:"password"`
	CityCode    string  `json:"cityCode"`
	AreaCode    *string `json:"areaCode"`
}

type registrationResult struct {
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	ReviewedAt *time.Time `json:"reviewedAt,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

type registrationItem struct {
	ID                string `json:"id"`
	UnitName          string `json:"unitName"`
	CreditCode        string `json:"creditCode"`
	ContactName       string `json:"contactName"`
	Phone             string `json:"phone"`
	Username          string `json:"username"`
	AreaCode          string `json:"areaCode"`
	District          string `json:"district"`
	RequestedDistrict string `json:"requestedDistrict,omitempty"`
	ReviewConflict    bool   `json:"reviewConflict,omitempty"`
	Reviewer          string `json:"reviewer,omitempty"`
	ReviewRole        Role   `json:"reviewerRole,omitempty"`
	SubjectID         string `json:"subjectId,omitempty"`
	PendingCount      int64  `json:"pendingCount,omitempty"`
	registrationResult
	sequence int64
}

type registrationDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Verified bool   `json:"verified"`
}

// normalizeRegistration 用途 规范注册资料并核对城市入口与申请人选择的行政归属。
// 参数 input 为注册资料，通用入口和旧客户端允许省略城市代码。
// 返回值 资料有效且所选辖区符合入口限制时为真。
func normalizeRegistration(input *registrationInput) bool {
	if input.CityCode != "" && (input.AreaCode == nil ||
		geoarea.CityCodeForArea(*input.AreaCode) != input.CityCode) {
		return false
	}

	input.UnitName = strings.TrimSpace(input.UnitName)
	input.CreditCode = strings.ToUpper(strings.TrimSpace(input.CreditCode))
	input.ContactName = strings.TrimSpace(input.ContactName)
	input.Phone = strings.TrimSpace(input.Phone)
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	return registrationText(input.UnitName, 200, false) && registrationText(input.ContactName, 100, false) &&
		validCreditCode(input.CreditCode) && registrationPhone.MatchString(input.Phone) &&
		usernamePattern.MatchString(input.Username) && strongPassword(input.Password) &&
		!strings.ContainsRune(input.Password, 0) && (input.AreaCode == nil || activeNames[*input.AreaCode] != "")
}

// registrationDistrictLabel 按注册和审批界面的口径显示行政归属。
// 参数 area 为审核或申请人选择的区划代码。
// 返回值 显示名称，未知代码返回空字符串。
func registrationDistrictLabel(area string) string {
	if geoarea.IsCityCode(area) && districtNames[area] != "" {
		return districtNames[area] + "本级"
	}
	return districtNames[area]
}

// registrationText 检查申请和审核文字可安全存储及展示。
// 参数 value 为已去首尾空白的内容，limit 为字符上限，optional 表示是否允许为空。
// 返回值 内容满足长度和字符约束时为真。
func registrationText(value string, limit int, optional bool) bool {
	return (optional || value != "") && utf8.RuneCountInString(value) <= limit &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

// validCreditCode 按 GB 32100 校验统一社会信用代码和登记机关行政区划段。
// 参数 code 为规范化后的 18 位信用代码。
// 返回值 代码字符、区划段及校验位正确时为真。
func validCreditCode(code string) bool {
	return creditcode.Valid(code)
}

// lookupFingerprint 解码申请回执密钥并生成用于数据库查询的摘要。
// 参数 code 为原样保存的私密查询码。
// 返回值 查询摘要以及编码是否合法。
func lookupFingerprint(code string) ([32]byte, bool) {
	if len(code) != 43 {
		return [32]byte{}, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || len(raw) != 32 {
		return [32]byte{}, false
	}
	return sha256.Sum256(raw), true
}

// registrationStoreError 将预期的数据库约束冲突转换为稳定业务错误。
// 参数 err 为注册事务执行错误。
// 返回值 可向调用方区分的冲突或原始错误。
func registrationStoreError(err error) error {
	if errors.Is(err, directory.ErrRegistrationUnitConflict) {
		return errRegistrationUnit
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	switch pgErr.ConstraintName {
	case "access_accounts_username_key":
		return errRegistrationUsername
	case "access_accounts_subject_id_key":
		return errRegistrationAccount
	case "operator_registrations_approved_code":
		return errRegistrationPending
	case "directory_parties_kind_scope", "directory_parties_kind_name", "directory_parties_kind_code":
		return errRegistrationUnit
	default:
		return err
	}
}

// registrationFields 用途 读取收件辖区、核对提示，并恢复审核人获准查看的账号和手机号。
// 参数 ctx 为通过审核权限校验的上下文，item 为接收业务值的对象，row 为查询行。
// 返回值 查询、扫描或解密错误。
func registrationFields(ctx context.Context, item *registrationItem, row pgx.Row) error {
	var requestedArea, phone, username, usernameCiphertext string
	err := row.Scan(&item.ID, &item.sequence, &item.UnitName, &item.CreditCode, &item.ContactName,
		&phone, &username, &usernameCiphertext, &item.AreaCode, &requestedArea, &item.ReviewConflict, &item.Status,
		&item.CreatedAt, &item.ReviewedAt,
		&item.Reason, &item.Reviewer, &item.ReviewRole, &item.SubjectID, &item.PendingCount)
	if err != nil {
		return err
	}
	item.Phone, err = privacy.OpenText(ctx, registrationPhoneDomain, phone)
	if err != nil {
		return err
	}
	item.Username, err = privacy.OpenIdentifier(ctx, accountUsernameDomain, username, usernameCiphertext)
	if err != nil {
		return err
	}
	item.District = registrationDistrictLabel(item.AreaCode)
	item.RequestedDistrict = registrationDistrictLabel(requestedArea)
	if item.District == "" {
		item.District = "辖区待核实"
	}
	return nil
}

// 已校验的六位行政代码以前四位标识地市。同市沿用核定区县，跨市或尚未核定的申请
// 只交给填报辖区核对。未填辖区的旧申请及已办结记录保留原权限范围。
const registrationReviewConflict = `(status='pending' AND requested_area_code<>''
	AND left(requested_area_code,4)<>left(area_code,4))`

const registrationReviewArea = `CASE WHEN ` + registrationReviewConflict + `
	THEN requested_area_code ELSE area_code END`

const registrationScope = `($2::text[] IS NULL OR (` + registrationReviewArea + `)=ANY($2))`

const registrationColumns = `id::text,sequence,unit_name,credit_code,contact_name,phone,username,username_ciphertext,
	` + registrationReviewArea + `,requested_area_code,` + registrationReviewConflict + `,
	status,created_at,reviewed_at,reason,COALESCE(reviewer_name,''),
	COALESCE(reviewer_role,''),COALESCE(subject_id::text,'')`
