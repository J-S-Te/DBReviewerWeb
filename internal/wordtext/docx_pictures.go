package wordtext

import (
	"archive/zip"
	"encoding/xml"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"path"
	"strings"
)

const (
	docxDocumentRelationships = "word/_rels/document.xml.rels"
	documentRelationships     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	strictDocumentRelations   = "http://purl.oclc.org/ooxml/officeDocument/relationships"
	drawingNamespace          = "http://schemas.openxmlformats.org/drawingml/2006/main"
	strictDrawingNamespace    = "http://purl.oclc.org/ooxml/drawingml/main"
	vmlNamespace              = "urn:schemas-microsoft-com:vml"
	maxDOCXPictureReferences  = 256
	maxDOCXPictureParts       = 64
	maxDOCXPictureHeader      = 256 << 10
	maxDOCXPictureBytes       = 2 << 20
	maxDOCXPicturesBytes      = 8 << 20
)

type docxPictureRef struct {
	paragraph int
	relation  string
}

type docxPictureRelationship struct {
	ID         string `xml:"Id,attr"`
	Type       string `xml:"Type,attr"`
	Target     string `xml:"Target,attr"`
	TargetMode string `xml:"TargetMode,attr"`
}

// DOCXWithPictures 用途 读取正文及图片位置，按需保留受限的图片数据。
// 参数 source 与 size 为 DOCX 归档内容和大小，includeData 表示是否需要图片数据。
// 返回值 有序正文段落及其图片，或读取正文失败时的错误。
func DOCXWithPictures(source io.ReaderAt, size int64, includeData bool) ([]Paragraph, []EmbeddedPicture, error) {
	archive, part, err := readDOCXSource(source, size)
	if err != nil {
		return nil, nil, err
	}
	state, err := decodeDOCXBody(part, true)
	if err != nil {
		return nil, nil, err
	}
	return state.paragraphs, docxBodyPictures(archive.File, state.pictures, includeData), nil
}

// capturePicture 用途 记录正文中实际用于绘图或 VML 图形的内嵌媒体关系。
// 参数 node 为已进入当前正文段落的图像元素。
// 返回值 无。
func (p *paragraphReader) capturePicture(node xml.StartElement) {
	if len(p.pictures) >= maxDOCXPictureReferences {
		return
	}
	var attr string
	switch {
	case node.Name.Local == "blip" &&
		(node.Name.Space == drawingNamespace || node.Name.Space == strictDrawingNamespace):
		attr = "embed"
	case node.Name.Local == "imagedata" && node.Name.Space == vmlNamespace:
		attr = "id"
	default:
		return
	}
	if insideRemovedDOCXRun(p.stack) || !isDOCXPictureContainer(p.stack, attr) {
		return
	}
	for _, item := range node.Attr {
		if item.Name.Local == attr && item.Value != "" &&
			(item.Name.Space == documentRelationships || item.Name.Space == strictDocumentRelations) {
			p.pictures = append(p.pictures, docxPictureRef{len(p.paragraphs) + 1, item.Value})
			return
		}
	}
}

// isDOCXPictureContainer 用途 验证图片实际位于对应的正文绘图中。
// 参数 stack 为图像元素及其父级，attr 为对应的嵌入关系属性。
// 返回值 在可见图片容器中时为真。
func isDOCXPictureContainer(stack []xml.Name, attr string) bool {
	for _, name := range stack {
		if !isWordName(name) {
			continue
		}
		switch name.Local {
		case "drawing":
			if attr == "embed" {
				return true
			}
		case "pict", "object":
			if attr == "id" {
				return true
			}
		}
	}
	return false
}

// docxImageTargets 用途 将主文档中的内部图片关系解析为同一归档内的成员路径。
// 参数 entries 为 DOCX 归档成员。
// 返回值 可唯一定位的关系编号及其图片路径，关系文件缺失或损坏时为空。
func docxImageTargets(entries []*zip.File) map[string]string {
	part, err := readDOCXXMLPart(entries, docxDocumentRelationships)
	if err != nil {
		return nil
	}
	var relations struct {
		XMLName xml.Name                  `xml:"http://schemas.openxmlformats.org/package/2006/relationships Relationships"`
		Items   []docxPictureRelationship `xml:"http://schemas.openxmlformats.org/package/2006/relationships Relationship"`
	}
	if xml.Unmarshal(part, &relations) != nil {
		return nil
	}
	targets := make(map[string]string, len(relations.Items))
	for _, relation := range relations.Items {
		if relation.ID == "" {
			continue
		}
		if _, exists := targets[relation.ID]; exists {
			targets[relation.ID] = ""
			continue
		}
		targets[relation.ID] = docxInternalImageTarget(relation)
	}
	return targets
}

// docxInternalImageTarget 用途 把内部图片的关系地址转换为安全的归档成员名称。
// 参数 relation 为 OPC 图片关系的类型、目标和模式。
// 返回值 归档根目录内的图片路径，外链或无法解析时为空。
func docxInternalImageTarget(relation docxPictureRelationship) string {
	if (relation.Type != documentRelationships+"/image" &&
		relation.Type != strictDocumentRelations+"/image") ||
		(relation.TargetMode != "" && relation.TargetMode != "Internal") {
		return ""
	}
	target, err := url.Parse(relation.Target)
	if err != nil || target.Scheme != "" || target.Host != "" || target.User != nil ||
		target.Opaque != "" || target.ForceQuery || target.RawQuery != "" || target.Fragment != "" ||
		target.Path == "" || strings.ContainsAny(target.Path, "\\\x00") {
		return ""
	}
	relative := target.Path
	if strings.HasPrefix(relative, "/") {
		relative = strings.TrimPrefix(relative, "/")
	} else {
		relative = path.Dir(mainPart) + "/" + relative
	}
	cleaned := path.Clean(relative)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return ""
	}
	return cleaned
}

// docxBodyPictures 用途 校验正文锚点所引用图片并按原件顺序配对。
// 参数 entries 为归档成员，refs 为正文内的关系锚点，includeData 表示是否保留发送用图片。
// 返回值 可定位的内嵌图片。
func docxBodyPictures(entries []*zip.File, refs []docxPictureRef, includeData bool) []EmbeddedPicture {
	if len(refs) == 0 {
		return nil
	}
	targets := docxImageTargets(entries)
	parts := make(map[string]*zip.File, len(entries))
	for _, entry := range entries {
		if _, exists := parts[entry.Name]; exists {
			parts[entry.Name] = nil
		} else {
			parts[entry.Name] = entry
		}
	}
	result := make([]EmbeddedPicture, 0, min(len(refs), maxDOCXPictureParts))
	cache := make(map[*zip.File]EmbeddedPicture)
	seen := make(map[docxPictureRef]bool)
	budget := maxDOCXPicturesBytes
	for _, ref := range refs {
		target := targets[ref.relation]
		key := docxPictureRef{ref.paragraph, target}
		file := parts[target]
		if target == "" || file == nil || seen[key] {
			continue
		}
		seen[key] = true
		picture, cached := cache[file]
		if !cached && len(cache) < maxDOCXPictureParts {
			picture = readDOCXPicture(file, includeData, budget)
			cache[file] = picture
		}
		if picture.MIME == "" {
			continue
		}
		picture.Paragraph = ref.paragraph
		if len(picture.Data) > budget {
			picture.Data = nil
		}
		budget -= len(picture.Data)
		result = append(result, picture)
	}
	return result
}

// readDOCXPicture 用途 验证目标是受支持的图片并按预算读取可发送的图片字节。
// 参数 file 为目标归档成员，includeData 为发送图片开关，budget 为本份剩余图片字节。
// 返回值 图片存在证据和可选数据，文件不可核验时返回零值。
func readDOCXPicture(file *zip.File, includeData bool, budget int) EmbeddedPicture {
	if file.UncompressedSize64 == 0 || file.FileInfo().IsDir() {
		return EmbeddedPicture{}
	}
	header, err := file.Open()
	if err != nil {
		return EmbeddedPicture{}
	}
	config, format, err := image.DecodeConfig(io.LimitReader(header, maxDOCXPictureHeader))
	header.Close()
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return EmbeddedPicture{}
	}
	picture := EmbeddedPicture{MIME: "image/" + format}
	if !includeData || (format != "jpeg" && format != "png") ||
		file.UncompressedSize64 > uint64(min(maxDOCXPictureBytes, budget)) ||
		config.Width < 20 || config.Height < 20 || config.Width > 5000 || config.Height > 5000 {
		return picture
	}
	reader, err := file.Open()
	if err != nil {
		return EmbeddedPicture{}
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxDOCXPictureBytes+1))
	if err != nil || len(data) == 0 || len(data) > min(maxDOCXPictureBytes, budget) {
		return EmbeddedPicture{}
	}
	picture.Data = data
	return picture
}
