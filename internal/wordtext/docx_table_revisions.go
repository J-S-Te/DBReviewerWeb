package wordtext

import (
	"bytes"
	"encoding/xml"
	"io"
)

type tableRevisionElement struct {
	name    xml.Name
	offset  int
	deleted bool
}

// visibleWordTables 用途 在解析和预览共用的正文副本中排除已删除的整行或单元格。
// 参数 part 为已受大小限制的 Word 正文 XML，原字节保持不变。
// 返回值 保留其余元素原始字节的正文，XML 无效或嵌套超限时返回 ErrInvalid。
func visibleWordTables(part []byte) ([]byte, error) {
	// 只用字面量跳过无相关标记的普通文档，实际删除判断必须校验 XML 层级与命名空间。
	if !bytes.Contains(part, []byte("cellDel")) &&
		(!bytes.Contains(part, []byte("trPr")) || !bytes.Contains(part, []byte("del"))) {
		return part, nil
	}
	decoder := xml.NewDecoder(bytes.NewReader(part))
	var output bytes.Buffer
	var stack []tableRevisionElement
	for {
		start := decoder.InputOffset()
		token, err := decoder.Token()
		if err == io.EOF && len(stack) == 0 {
			return output.Bytes(), nil
		}
		if err != nil {
			return nil, ErrInvalid
		}
		switch node := token.(type) {
		case xml.StartElement:
			if len(stack) >= 128 {
				return nil, ErrInvalid
			}
			if deletesWordTableElement(node.Name, stack) {
				stack[len(stack)-2].deleted = true
			}
			stack = append(stack, tableRevisionElement{name: node.Name, offset: output.Len()})
		case xml.EndElement:
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if last.deleted {
				// 属性标志出现在容器开始之后，闭合时统一去掉整个子树，包括其中的嵌套表。
				output.Truncate(last.offset)
				continue
			}
		case xml.Directive:
			return nil, ErrInvalid
		}
		output.Write(part[start:decoder.InputOffset()])
	}
}

// deletesWordTableElement 用途 只认当前行属性的删除标志和当前单元格属性的单格删除标志。
// 参数 name 为当前元素，stack 为不含该元素的 XML 祖先路径。
// 返回值 祖父元素应整段排除时为真，历史属性、段落或文字的删除标记返回假。
func deletesWordTableElement(name xml.Name, stack []tableRevisionElement) bool {
	if len(stack) < 2 || !isWordName(name) || name.Local != "del" && name.Local != "cellDel" {
		return false
	}
	parent, owner := stack[len(stack)-1].name, stack[len(stack)-2].name
	if !isWordName(parent) || !isWordName(owner) {
		return false
	}
	return name.Local == "del" && parent.Local == "trPr" && owner.Local == "tr" ||
		name.Local == "cellDel" && parent.Local == "tcPr" && owner.Local == "tc"
}
