package filingaudit

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestCitationRecoveryBoundaries 用途 验证只能恢复唯一的排版差异，保留实际标点和空白。
// 参数 t 为原文和模型引文的对照测试上下文。
// 返回值 无，改写事实、误取重句或返回非原句时失败。
func TestCitationRecoveryBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, source, quote, want string }{
		{"句中截取", "该中心负责日常管理，另设值班组。", "该中心负责日常管理。", "该中心负责日常管理，"},
		{"末尾补句号", "档案保存在本地机房", "档案保存在本地机房。", "档案保存在本地机房"},
		{"空白和全角", "位置：Ａ１栋\n机房（主）", "位置:A1栋机房(主)", "位置：Ａ１栋\n机房（主）"},
		{"原件勾选", "☑第二级\t☐第三级", "√第二级 □第三级", "☑第二级\t☐第三级"},
		{"勾选变更", "☑第二级 ☐第三级", "□第二级 √第三级", ""},
		{"重复独立整句", "甲部门负责管理。甲部门负责管理。", "甲部门负责管理", "甲部门负责管理"},
		{"重复片段", "甲部门负责管理内网。甲部门负责管理外网。", "甲部门负责管理", ""},
		{"小数截半", "每日访问量为1.2万人", "每日访问量为1.", ""},
		{"整数截半", "每日访问量为100人", "每日访问量为10", ""},
		{"排版后重复", "甲部门负责 管理，甲部门负责管理；", "甲部门负责管理。", ""},
		{"否定", "本系统不提供对外服务。", "本系统提供对外服务。", ""},
		{"级别", "业务定级为第三级。", "业务定级为第二级。", ""},
		{"部门", "日常管理由甲科负责，定期报告。", "日常管理由乙科负责。", ""},
		{"小数点", "访问量为1.2万人。", "访问量为12万人。", ""},
		{"负号", "温度下限为-10度", "温度下限为10度", ""},
		{"日期", "定级时间2026-11-02", "定级时间2026-1-102", ""},
		{"数字断开", "系统编号为12 34", "系统编号为1234", ""},
		{"编号大小写", "系统编号为abc123", "系统编号为ABC123", ""},
		{"截掉全角小数", "登记访问量为１.２万人", "登记访问量为1", ""},
		{"截掉负号", "温度为-１２摄氏度以下", "12摄氏度以下", ""},
		{"截掉前置否定", "本系统未提供线上查询服务", "提供线上查询服务。", ""},
		{"截掉前置否定原文", "该服务不允许外部用户访问", "允许外部用户访问", ""},
		{"截断数字", "记录总数是３０条", "记录总数是3。", ""},
		{"中间断句", "服务范围为内网，外网不开放。", "服务范围为内网外网不开放。", ""},
		{"短句", "安全分工，内部分配", "安全分工。", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := modelCitationQuote(aiCitation{Quote: tc.quote}, preparedSource{Prompt: promptSource{Text: tc.source}})
			if ok != (tc.want != "") || got != tc.want {
				t.Fatalf("原文定位 %q，预期 %q", got, tc.want)
			}
		})
	}
}

// relationCitationClient 用途 仅替换内存模型的一条引文，保留真实请求编排和其余有效回执。
// 参数 t 为测试上下文，quotes 为各次请求的替代引文，缺省时保留原文。
// 返回值 测试客户端及每次请求的关系键记录。
func relationCitationClient(t *testing.T, quotes ...string) (*ModelClient, *[][]string) {
	t.Helper()
	client, calls := relationResumeClient(t, func(int, string) bool { return true })
	transport := client.client.Transport
	client.client.Transport = catalogTransport(func(req *http.Request) (*http.Response, error) {
		n := len(*calls)
		resp, err := transport.RoundTrip(req)
		if err != nil || n >= len(quotes) {
			return resp, err
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		original := "保存图书借阅记录"
		if strings.Contains(string(raw), original+"，另有历史档案") {
			original += "，另有历史档案"
		}
		content := strings.Replace(string(raw), original, quotes[n], 1)
		if content == string(raw) {
			t.Fatal("预期替换的引文不存在")
		}
		resp.Body = io.NopCloser(strings.NewReader(content))
		return resp, nil
	})
	return client, calls
}

// TestRelationCitationRetry 用途 仅对无法按原文恢复的关系补审一次，保留同窗已验收的待核项。
// 参数 t 为内存模型下的调度、引文和断点测试上下文。
// 返回值 无，补审扩大范围、虚报通过或遗漏剩余失败原因时失败。
func TestRelationCitationRetry(t *testing.T) {
	doc := relationResumeReport("甲")
	doc.Lines[4].Text = "保存图书借阅记录，另有历史档案。"
	doc.Lines = append(doc.Lines, Line{Location: "第 6 段", Text: "R01 责任主体"},
		Line{Location: "第 7 段", Text: "责任主体为甲单位。"},
		Line{Location: "第 8 段", Text: "R05 安全分工"},
		Line{Location: "第 9 段", Text: "安全管理由甲单位负责。"})
	docs := []Document{doc}
	for _, tc := range []struct {
		name     string
		quotes   []string
		attempts int
		failed   bool
	}{
		{"排版原地恢复", []string{"保存图书借阅记录。"}, 1, false},
		{"错引单项补审", []string{"保存机房值班记录"}, 2, false},
		{"两次均错引", []string{"保存机房值班记录", "保存设备运行记录"}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, calls := relationCitationClient(t, tc.quotes...)
			result := client.ReviewRelations(t.Context(), docs, nil)
			if len(*calls) != tc.attempts || len((*calls)[0]) != 2 || tc.attempts == 2 && !slices.Equal((*calls)[1], []string{"business_data"}) {
				t.Fatalf("错误的请求范围 %v", *calls)
			}
			for _, item := range result.Items {
				if item.Status != "pending" {
					t.Fatal("有效的业务待核不得变为通过")
				}
			}
			if tc.failed {
				if len(result.Items) != 1 || result.Items[0].Key != "responsibility" || !result.RelationRetryable ||
					len(result.RelationWindows) != 1 || !strings.Contains(strings.Join(result.Limitations, " "), "右侧R04") ||
					!strings.Contains(strings.Join(result.Limitations, " "), "补审后") {
					t.Fatalf("未保留准确的执行缺口 %+v", result)
				}
				done := client.ReviewRelationsResuming(t.Context(), docs, nil, result)
				if len(*calls) != 3 || !slices.Equal((*calls)[2], []string{"business_data"}) || len(done.Items) != 2 || done.RelationRetryable {
					t.Fatalf("续审丢失同窗结果 %v", *calls)
				}
				return
			}
			if len(result.Items) != 2 || result.RelationRetryable || strings.Contains(strings.Join(result.Limitations, " "), "引文") {
				t.Fatalf("成功后有残留失败 %+v", result)
			}
			if tc.attempts == 1 && result.Items[0].Evidence[1].Quote != "保存图书借阅记录，" {
				t.Fatal("应保存实际原文")
			}
		})
	}
}

// TestRelationCitationGate 用途 检查补审必须再次经过同案预算，拒绝时保留失败原因和续审入口。
// 参数 t 为仅允许一次模型调用的内存测试环境。
// 返回值 无，越过预算、伪造完成或丢弃原始定位失败时测试失败。
func TestRelationCitationGate(t *testing.T) {
	client, calls := relationCitationClient(t, "虚构的承载数据")
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error {
		if len(*calls) > 0 {
			return ErrModelCallBudget
		}
		return nil
	})
	result := client.ReviewRelations(ctx, []Document{relationResumeReport("甲")}, nil)
	reasons := strings.Join(result.Limitations, " ")
	if len(*calls) != 1 || !result.RelationRetryable || len(result.Items) != 0 ||
		!strings.Contains(reasons, "上限") || !strings.Contains(reasons, "右侧R04") {
		t.Fatalf("补审门禁或原因错误 %v %s", *calls, reasons)
	}
}

// TestRelationCitationFirstPassBudget 用途 验证各对象的首轮机会优先于引文补审。
// 参数 t 为四窗口预算测试上下文。
// 返回值 无，补审占用其他对象首轮或丢失未完成标记时失败。
func TestRelationCitationFirstPassBudget(t *testing.T) {
	client, calls := relationCitationClient(t, "保存设备维护记录")
	docs := []Document{relationResumeReport("甲"), relationResumeReport("乙"), relationResumeReport("丙"), relationResumeReport("丁")}
	result := client.ReviewRelations(t.Context(), docs, nil)
	if len(*calls) != 4 || len(result.Items) != 3 || !result.RelationRetryable || !strings.Contains(strings.Join(result.Limitations, " "), "右侧R04") {
		t.Fatalf("预算异常 %v %+v", *calls, result)
	}
	done := client.ReviewRelationsResuming(t.Context(), docs, nil, result)
	if len(*calls) != 5 || len(done.Items) != 4 || done.RelationRetryable {
		t.Fatalf("已核对象不应重新送审 %v", *calls)
	}
}
