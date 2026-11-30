package filingaudit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekVisualCropStaysWithinApprovedRegion 用途为验证审批绑定原件、图像裁切和会话传递的完整链路。
// 参数 t 提供本地模型替身和内存生成的虚构样张。
// 返回值 无。
func TestDeepSeekVisualCropStaysWithinApprovedRegion(t *testing.T) {
	data := []byte("synthetic-document")
	config := defaultDeepSeekConfig()
	config.VisionRegions = []VisionRegion{{
		SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), RuleID: "assets", Question: "读取拓扑图节点标签",
		PDFPage: 3, ImageWidth: 4, ImageHeight: 4, Crop: VisionRect{1, 1, 2, 2},
		Redactions: []VisionRect{{0, 0, 1, 1}},
	}}
	model := newDeepSeek(config, "fixture-key")
	var reads int
	reader := func(_ context.Context, region VisionRegion) (Image, bool) {
		reads++
		if region.PDFPage != 3 {
			t.Errorf("读取了未批准页面 %d", region.PDFPage)
		}
		picture := image.NewRGBA(image.Rect(0, 0, 4, 4))
		picture.Set(0, 0, color.RGBA{R: 255, A: 255})
		picture.Set(1, 1, color.RGBA{R: 255, A: 255})
		picture.Set(2, 2, color.RGBA{G: 255, A: 255})
		var original bytes.Buffer
		if err := png.Encode(&original, picture); err != nil {
			t.Fatal(err)
		}
		return Image{Data: original.Bytes(), MIME: "image/png", Location: "第 3 页"}, true
	}
	wrong := []byte("other-document")
	if images := model.ApprovedVisualImages(t.Context(), bytes.NewReader(wrong), int64(len(wrong)), reader); len(images) != 0 || reads != 0 {
		t.Fatalf("摘要不匹配的原件不应触发图像读取：%d 次", reads)
	}
	images := model.ApprovedVisualImages(t.Context(), bytes.NewReader(data), int64(len(data)), reader)
	if len(images) != 1 || !images[0].Approved || reads != 1 {
		t.Fatalf("审批图像应生成一个裁切区域，实际 %d", len(images))
	}
	var vision, continuation atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch {
		case bytes.Contains(raw, []byte("data:image/png;base64,")):
			vision.Add(1)
			assertVisualCropRequest(t, raw)
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"status\":\"observed\",\"value\":\"拓扑图可见核心交换机\"}"}}]}`)
		case bytes.Contains(raw, []byte(`"visual_followup"`)) || bytes.Contains(raw, []byte(`\"visual_followup\"`)):
			continuation.Add(1)
			if !bytes.Contains(raw, []byte("拓扑图可见核心交换机")) {
				t.Error("视觉观察未回到原材料会话")
			}
			writeVisualCheckFixture(w, "V1", true)
		case bytes.Contains(raw, []byte("fileReviews")):
			if !bytes.Contains(raw, []byte("拓扑图可见核心交换机")) || !bytes.Contains(raw, []byte(`\"kind\":\"image\"`)) {
				t.Error("终审缺少可定位的视觉观察")
			}
			writeVisualCheckFixture(w, "S1", false)
		default:
			t.Errorf("无文字的文件不应额外发送单件文字请求")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model.endpoint = server.URL
	doc := Document{AttachmentID: "approved-image", FileName: "合成报告.pdf", Kind: report, Images: images}
	result, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if err != nil || vision.Load() != 1 || continuation.Load() != 1 {
		t.Fatalf("视觉请求 %d 次，续审 %d 次，错误 %v", vision.Load(), continuation.Load(), err)
	}
	for _, check := range result.Checks {
		if check.RuleID == "assets" && len(check.Evidence) == 1 && check.Evidence[0].Kind == "image" &&
			strings.Contains(check.Evidence[0].Location, "第 3 页") {
			return
		}
	}
	t.Fatal("终审未保留视觉证据的物理页")
}

// assertVisualCropRequest 用途为解码实际发送的视觉请求并检查敏感像素已遮盖。
// 参数 t、raw 为测试上下文和本地替身收到的请求。
// 返回值 无。
func assertVisualCropRequest(t *testing.T, raw []byte) {
	t.Helper()
	var request struct {
		Messages       []struct{ Content json.RawMessage }
		ResponseFormat map[string]string `json:"response_format"`
	}
	if err := json.Unmarshal(raw, &request); err != nil || len(request.Messages) != 2 {
		t.Errorf("视觉请求结构错误：%v", err)
		return
	}
	var parts []visualContent
	if err := json.Unmarshal(request.Messages[1].Content, &parts); err != nil || len(parts) != 2 ||
		parts[1].Type != "image_url" || request.ResponseFormat["type"] != "json_object" {
		t.Errorf("视觉请求没有使用标准图像及 JSON 格式：%v", err)
		return
	}
	wire, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[1].ImageURL["url"], "data:image/png;base64,"))
	if err != nil {
		t.Error(err)
		return
	}
	picture, err := png.Decode(bytes.NewReader(wire))
	if err != nil {
		t.Error(err)
		return
	}
	if picture.Bounds().Dx() != 2 || picture.Bounds().Dy() != 2 ||
		color.RGBAModel.Convert(picture.At(0, 0)) != (color.RGBA{A: 255}) ||
		color.RGBAModel.Convert(picture.At(1, 1)) != (color.RGBA{G: 255, A: 255}) {
		t.Error("发送的 PNG 未按批准区域裁切或敏感像素未遮盖")
	}
}

// writeVisualCheckFixture 用途为输出带一个视觉出处的结构化审核结果。
// 参数 w、source、followup 为响应、实际出处编号及续审状态。
// 返回值 无。
func writeVisualCheckFixture(w http.ResponseWriter, source string, followup bool) {
	var items []aiItem
	for _, rule := range Rules() {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "仍需复核"}
		if rule.ID == "assets" {
			item.Evidence = []aiCitation{{source, "拓扑图可见核心交换机"}}
		}
		items = append(items, item)
	}
	result := map[string]any{"items": items}
	if followup {
		result["comparisons"] = []aiItem{}
	}
	out, _ := json.Marshal(result)
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, out)
}
