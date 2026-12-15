package filingaudit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"image"
	"slices"
	"strings"
)

// topologyScene 仅用于单图核验。实例索引和坐标均不进入公开审计、原图摘录及其他材料。
type topologyScene struct {
	devices, nodes         []topologyVisionAsset
	zones, legacy          []string
	edges                  []topologyEdge
	structured, incomplete bool
	pending                []AuditSubcheck
	observations           []ModelReviewReceipt
	labels                 map[int]string
	byName                 map[string][]int
	byID                   map[string][]int
	vertices               []topologyVisionAsset
}

// parseTopologyScene 用途 先建立本图的节点索引，再按图内实例、外框和线型核对端点。
// 参数 job 为本图的原件和正文，reply 为同一次视觉转录。
// 返回值 分类型图示及每条原始记录的处理去向。
func parseTopologyScene(job targetVisionJob, reply topologyVisionReceipt) topologyScene {
	scene := topologyScene{byName: map[string][]int{}, byID: map[string][]int{}, labels: map[int]string{}}
	devices := reply.Devices
	if len(devices) == 0 || string(devices) == "null" {
		devices = reply.Assets
	}
	scene.devices = scene.readNodes(devices, topologyAssetIdentityField, 40)
	scene.nodes = scene.readNodes(reply.Nodes, topologyDimensionKey("nodes"), 100)
	scene.vertices = slices.Concat(scene.devices, scene.nodes)
	for i, v := range scene.vertices {
		name := topologyLabelKey(topologyNodeName(v))
		scene.byName[name] = append(scene.byName[name], i)
		if key := strings.TrimSpace(v.Instance); key != "" {
			scene.byID[key] = append(scene.byID[key], i)
		}
	}
	for i, node := range scene.vertices {
		key := strings.TrimSpace(node.Parent)
		if ids := scene.byID[key]; len(ids) > 0 {
			node.Parent = ""
			if len(ids) == 1 && ids[0] != i {
				node.Parent = topologyNodeName(scene.vertices[ids[0]])
			}
			scene.vertices[i] = node
		}
	}
	scene.devices, scene.nodes = scene.vertices[:len(scene.devices)], scene.vertices[len(scene.devices):]
	var zones []json.RawMessage
	if json.Unmarshal(reply.Zones, &zones) == nil {
		for i, raw := range zones {
			name := visionLabel(raw)
			if !specificTargetAssetName(name) {
				scene.observe(i, topologyDimensionKey("zones"), "zone", "invalid")
				continue
			}
			status := "retained"
			if scene.groupLabel(name) {
				status = "context_only"
			} else {
				scene.zones = append(scene.zones, name)
			}
			scene.observe(i, topologyDimensionKey("zones"), "zone", status)
		}
	}
	scene.readEdges(job, reply.Connections)
	return scene
}

// observe 用途 记录固定枚举和原数组行号，绝不把业务名称或模型扩展字段写入审计。
// 参数 i 为从零开始的原始位置，field 为所属清单，kind 和 status 为类型及本机处理结果。
// 返回值 无。
func (scene *topologyScene) observe(i int, field, kind, status string) {
	if status == "ambiguous" || status == "invalid" || status == "unconfirmed" {
		scene.incomplete = true
		if field == topologyDimensionKey("links") {
			scene.structured = true
		}
	}
	if !knownObservationKind(kind) {
		kind = ""
	}
	scene.observations = append(scene.observations, ModelReviewReceipt{RuleID: "assets", Field: field,
		ObservationIndex: i + 1, Kind: kind, Status: status, ReceiptType: visionElement})
}

// readNodes 用途 分离不可解析节点与可核实节点，保留原序号和版面位置的区别。
// 参数 raw 为设备或逻辑节点数组，field 为来源类别，limit 为核验上限。
// 返回值 安全范围内的有效项，超限多保留一项供图示范围检查报告。
func (scene *topologyScene) readNodes(raw []byte, field string, limit int) []topologyVisionAsset {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		scene.incomplete = scene.incomplete || len(raw) > 0
		return nil
	}
	var out []topologyVisionAsset
	for i, part := range list {
		var v topologyVisionAsset
		if json.Unmarshal(part, &v) != nil || !specificTargetAssetName(topologyNodeName(v)) {
			scene.observe(i, field, "", "invalid")
			continue
		}
		kind := v.Kind
		if kind == "" {
			kind = "node"
			if field == topologyAssetIdentityField {
				kind = "device"
			}
		}
		scene.observe(i, field, kind, "retained")
		if v.Kind == "user" || v.Position == "boundary" || v.Position == "external" || v.Position == "layout" {
			v.Parent, v.DiagramZone = "", ""
		}
		out = append(out, v)
		if len(out) > limit {
			break
		}
	}
	return out
}

// groupLabel 用途 防止组合框或设备类别因名称在正文出现就被认定为独立安全域。
// 参数 name 为视觉模型列入区域清单的标签。
// 返回值 名称明确属于组合框、业务节点或设备时为真。
func (scene topologyScene) groupLabel(name string) bool {
	for _, i := range scene.byName[topologyLabelKey(name)] {
		kind := scene.vertices[i].Kind
		if kind != "" && kind != "zone" && kind != "network" {
			return true
		}
	}
	for _, suffix := range []string{"服务器", "交换机", "路由器", "防火墙", "网关", "主机", "数据库", "应用组", "设备组", "服务组", "集群"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// resolveEndpoint 用途 在本图内解析模型实例编号，绝不把内部编号直接作为设备名称。
// 参数 value 为名称或图内编号，point 为可选归一化连线落点。
// 返回值 原件可辨标签、节点索引、落点异常或归属框标志。
func (scene topologyScene) resolveEndpoint(value string, point []int) (string, int, string) {
	value = strings.TrimSpace(value)
	names := scene.byName[topologyLabelKey(value)]
	indexes := scene.byID[value]
	if len(indexes) == 0 {
		indexes = names
	}
	if len(indexes) == 0 {
		if len(point) > 0 && !validDiagramPoint(point) {
			return value, -1, "ambiguous"
		}
		return value, -1, ""
	}
	if len(indexes) != 1 || len(names) > 0 && !slices.Contains(names, indexes[0]) {
		return topologyNodeName(scene.vertices[indexes[0]]), -1, "ambiguous"
	}
	i := indexes[0]
	v := scene.vertices[i]
	name := topologyNodeName(v)
	if len(point) > 0 {
		if !validDiagramPoint(point) {
			return name, i, "ambiguous"
		}
		if parent := scene.byName[topologyLabelKey(v.Parent)]; len(parent) == 1 {
			group := scene.vertices[parent[0]]
			if (group.Kind == "group" || group.Kind == "zone") && touchesFrame(group.Box, point) {
				if touchesFrame(v.Box, point) {
					return name, i, "ambiguous"
				}
				return topologyNodeName(group), parent[0], "frame"
			}
		}
		if len(v.Box) > 0 && !touchesFrame(v.Box, point) {
			return name, i, "ambiguous"
		}
	}
	if len(scene.byName[topologyLabelKey(name)]) > 1 {
		return fmt.Sprintf("%s（图符%d）", name, i+1), i, ""
	}
	return name, i, ""
}

// validDiagramPoint 用途 校验归一化图像坐标。
// 参数 point 为横纵坐标对。
// 返回值 点在图内时为真。
func validDiagramPoint(point []int) bool {
	return len(point) == 2 && point[0] >= 0 && point[0] <= 1000 && point[1] >= 0 && point[1] <= 1000
}

// touchesFrame 用途 判断落点是否在可辨认框的四条边附近，框内部不算边缘。
// 参数 box 为左上和右下归一化坐标，p 为已校验端点。
// 返回值 在千分之八的定位误差内触及任一边时为真。
func touchesFrame(box, p []int) bool {
	if len(box) != 4 || !validDiagramPoint(box[:2]) || !validDiagramPoint(box[2:]) || box[0] >= box[2] || box[1] >= box[3] {
		return false
	}
	d := min(p[0]-box[0], box[2]-p[0], p[1]-box[1], box[3]-p[1])
	return d >= -8 && d <= 8
}

type topologyStroke struct {
	topologyEdge
	Start    []int `json:"start"`
	End      []int `json:"end"`
	Straight bool  `json:"straight"`
}

// readEdges 用途 按原数组顺序处理连线和旧端点对，避免被排除的结构化推断从兼容路径复活。
// 参数 job 为图像任务，raw 为本图连线数组。
// 返回值 无，累计可核连线、需看原图的疑点和不含原文的处理记录。
func (scene *topologyScene) readEdges(job targetVisionJob, raw []byte) {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		if len(raw) > 0 {
			scene.structured, scene.incomplete = true, true
		}
		return
	}
	typed := map[[2]string]bool{}
	strokes := make([]topologyStroke, len(entries))
	legacyPair := make([]bool, len(entries))
	for i, part := range entries {
		var edge topologyStroke
		if len(part) > 0 && part[0] == '{' {
			if json.Unmarshal(part, &edge) != nil {
				continue
			}
			if edge.From != "" || edge.To != "" || edge.Kind != "" || edge.Basis != "" {
				scene.structured = true
				strokes[i] = edge
				from, _, _ := scene.resolveEndpoint(edge.From, nil)
				to, _, _ := scene.resolveEndpoint(edge.To, nil)
				typed[[2]string{topologyLabelKey(from), topologyLabelKey(to)}] = true
				continue
			}
		}
		if pair := visionLabel(part); pair != "" {
			legacyPair[i] = true
			edge.From, edge.To, _ = topologyLinkPair(pair)
			edge.Kind, edge.Basis = "directed", "arrow"
			strokes[i] = edge
		}
	}
	seen := map[string]bool{}

	var pixels diagramPixels
	for i := range entries {
		stroke := strokes[i]
		legacy := legacyPair[i]
		edge, status := scene.resolveStroke(stroke)
		label := edge.diagramRelation()
		if legacy && typed[[2]string{topologyLabelKey(edge.From), topologyLabelKey(edge.To)}] || label != "" && seen[label] {
			status = "duplicate"
		}

		if status == "retained" && stroke.Straight && stroke.Basis != "dashed" && stroke.Kind != "via" && pixels.blank(job.image.Data, stroke.Start, stroke.End) {
			status = "unconfirmed"
		}
		switch status {
		case "frame", "retained":
			seen[label] = true
			if legacy && status != "frame" {
				scene.legacy = append(scene.legacy, label)
			} else {
				scene.edges = append(scene.edges, edge)
			}
		case "ambiguous":
			if label != "" && !seen[label] {
				seen[label] = true
				scene.pending = append(scene.pending, topologyFact(job, "links", topologyLinkTitle, label,
					"图中端点或同名实例无法唯一对应，请核对原图连线落点。", nil))
			}
		}
		kind := stroke.Kind
		if legacy {
			kind = "legacy"
		}
		if status == "retained" {
			scene.labels[len(scene.observations)] = label
		}
		scene.observe(i, topologyDimensionKey("links"), kind, status)
	}
}

// resolveStroke 用途 将几何落点和图符引用绑定为真实端点，同框、类型冲突和歧义不确认为连线。
// 参数 stroke 为模型转录的一条线。
// 返回值 仅供本地核对的端点及审计状态。
func (scene topologyScene) resolveStroke(stroke topologyStroke) (topologyEdge, string) {
	edge := stroke.topologyEdge
	if strings.TrimSpace(edge.From) == "" || strings.TrimSpace(edge.To) == "" {
		return edge, "invalid"
	}
	var from, to int
	var left, right string
	edge.From, from, left = scene.resolveEndpoint(edge.From, stroke.Start)
	edge.To, to, right = scene.resolveEndpoint(edge.To, stroke.End)
	if edge.Via != "" {
		var middle string
		edge.Via, _, middle = scene.resolveEndpoint(edge.Via, nil)
		if middle == "ambiguous" {
			return edge, "ambiguous"
		}
	}
	if left == "frame" || right == "frame" {
		if edge.Kind == "via" {
			return edge, "ambiguous"
		}
		edge.Kind = "group"
	}
	if edge.diagramRelation() == "" {
		return edge, "unconfirmed"
	}
	if left == "ambiguous" || right == "ambiguous" {
		return edge, "ambiguous"
	}
	if left == "frame" || right == "frame" {
		return edge, "frame"
	}
	if from >= 0 && to >= 0 && scene.vertices[from].Parent != "" && scene.vertices[from].Parent == scene.vertices[to].Parent &&
		(len(stroke.Start) == 0 || len(stroke.End) == 0) {
		// 组合框内的两成员若无起止点只有布局依据，不能确认直接连线。
		for _, i := range scene.byName[topologyLabelKey(scene.vertices[from].Parent)] {
			if scene.vertices[i].Kind == "group" {
				return edge, "unconfirmed"
			}
		}
	}
	return edge, "retained"
}

// resolvedObservations 用途 将原数组位置与实际图文验收状态对应，原文留在业务证据中。
// 参数 links 为同图已核实或保留待核的连线。
// 返回值 仅包含类型、原序号和状态的受限记录。
func (scene topologyScene) resolvedObservations(links []AuditSubcheck) []ModelReviewReceipt {
	statuses := map[string]string{}
	for _, link := range links {
		if len(link.Evidence) > 0 {
			statuses[link.Evidence[0].Quote] = link.Status
		}
	}
	for i, label := range scene.labels {
		scene.observations[i].Status = cmp.Or(statuses[label], "unconfirmed")
	}
	return scene.observations
}

type diagramPixels struct {
	decoded   image.Image
	attempted bool
}

// blank 用途 仅用白底图中的大段空白否决模型声称的直线，像素命中本身不能证明连接。
// 参数 raw 为本次送审图像，start 和 end 为归一化的两个直线触点。
// 返回值 两点之间存在明显空白时为真，弯折、短段和不可解码图像不据此判断。
func (p *diagramPixels) blank(raw []byte, start, end []int) bool {
	if !validDiagramPoint(start) || !validDiagramPoint(end) || len(raw) > maxVisionImageBytes {
		return false
	}
	if !p.attempted {
		p.attempted = true
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err == nil && validVisionImageSize(cfg.Width, cfg.Height) {
			if decoded, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
				p.decoded = decoded
			}
		}
	}
	if p.decoded == nil {
		return false
	}
	bounds := p.decoded.Bounds()
	dx := (end[0] - start[0]) * bounds.Dx() / 1000
	dy := (end[1] - start[1]) * bounds.Dy() / 1000
	if dx*dx+dy*dy < 24*24 {
		return false
	}
	gap := 0
	for i := 2; i <= 18; i++ {
		x := bounds.Min.X + start[0]*bounds.Dx()/1000 + dx*i/20
		y := bounds.Min.Y + start[1]*bounds.Dy()/1000 + dy*i/20
		if p.hasInk(x, y) {
			gap = 0
			continue
		}
		gap++
		if gap >= 8 {
			return true
		}
	}
	return false
}

// hasInk 用途 在有限坐标误差内查找非白色且可见的图线像素。
// 参数 x、y 是图像上的采样位置。
// 返回值 邻域存在可见墨迹时为真。
func (p *diagramPixels) hasInk(x, y int) bool {
	bounds := p.decoded.Bounds()
	radius := max(2, max(bounds.Dx(), bounds.Dy())/250)
	area := image.Rect(x-radius, y-radius, x+radius+1, y+radius+1).Intersect(bounds)
	for row := area.Min.Y; row < area.Max.Y; row++ {
		for col := area.Min.X; col < area.Max.X; col++ {
			r, g, b, a := p.decoded.At(col, row).RGBA()
			if min(r, g, b)+0x1000 < a {
				return true
			}
		}
	}
	return false
}
