package reportextract

import (
	"bufio"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var imageSensitiveText = regexp.MustCompile(`(?:^|[^0-9])([0-9]{17}[0-9Xx]|1[3-9][0-9]{9})(?:$|[^0-9])|涉密|机密|绝密`)

// RedactFilingImage 用途 在本机读取图像 OCR 坐标并遮盖任一识别出的号码或密级标记。
// 参数 ctx、source 为预提取任务和待外发候选的原图栅格字节。
// 返回值 脱敏 PNG、遮盖数和 OCR 或编码错误。OCR 失败时不返回可发送的图片。
func RedactFilingImage(ctx context.Context, source []byte) ([]byte, int, error) {
	result, err := cachedFilingImageOCR(ctx, source, "pixel-redaction", func() (filingImageOCRResult, error) {
		return redactFilingImage(ctx, source)
	})
	return bytes.Clone(result.data), result.regions, err
}

// redactFilingImage 用途 识别敏感区域并产生安全候选图，只保存遮盖后的像素。
// 参数 ctx、source 为后台执行上下文和原图栅格字节。
// 返回值 带遮盖数量的脱敏 PNG 或失败原因。
func redactFilingImage(ctx context.Context, source []byte) (filingImageOCRResult, error) {
	deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := requireOCRLanguages(deadline); err != nil {
		return filingImageOCRResult{}, err
	}
	data, err := runPDFTool(deadline, "tesseract", bytes.NewReader(source), 256<<10, errOCRUnavailable,
		"stdin", "stdout", "-l", ocrLanguages, "--psm", "11", "tsv")
	if err != nil {
		return filingImageOCRResult{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(source))
	if err != nil {
		return filingImageOCRResult{}, err
	}
	redacted := image.NewRGBA(img.Bounds())
	draw.Draw(redacted, redacted.Bounds(), img, img.Bounds().Min, draw.Src)
	regions, err := filingImageMasks(data, redacted.Bounds())
	if err != nil {
		return filingImageOCRResult{}, err
	}
	for _, rect := range regions {
		draw.Draw(redacted, rect, image.NewUniform(color.Black), image.Point{}, draw.Src)
	}
	var output bytes.Buffer
	if err := png.Encode(&output, redacted); err != nil {
		return filingImageOCRResult{}, err
	}
	if output.Len() > 2<<20 {
		return filingImageOCRResult{}, errDocument
	}
	return filingImageOCRResult{data: output.Bytes(), regions: len(regions)}, nil
}

// filingImageMasks 用途 按 OCR 阅读顺序查找跨行拆开的敏感内容，不将行间空白整块涂黑。
// 参数 data、bounds 为 TSV 词语记录及原始图片边界。
// 返回值 逐行遮盖范围，无有效词块或坐标损坏时返回错误并终止外发。
func filingImageMasks(data []byte, bounds image.Rectangle) ([]image.Rectangle, error) {
	type lineRange struct {
		key        string
		start, end int
		box        image.Rectangle
	}
	var lines []lineRange
	var text strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		cols := strings.SplitN(scanner.Text(), "\t", 12)
		if cols[0] != "5" {
			continue
		}
		if len(cols) != 12 {
			return nil, errDocument
		}
		word := strings.Join(strings.Fields(cols[11]), "")
		if word == "" {
			continue
		}
		box := tesseractWordBox(cols[6:10], bounds)
		if box.Empty() {
			return nil, errDocument
		}
		key := strings.Join(cols[1:5], ":")
		if len(lines) == 0 || lines[len(lines)-1].key != key {
			lines = append(lines, lineRange{key: key, start: text.Len()})
		}
		line := &lines[len(lines)-1]
		for _, ch := range word {
			if ch >= '０' && ch <= '９' {
				ch += '0' - '０'
			}
			text.WriteRune(ch)
		}
		line.end, line.box = text.Len(), line.box.Union(box)
	}
	if scanner.Err() != nil || len(lines) == 0 {
		return nil, errDocument
	}
	joined := text.String()
	spans := imageSensitiveText.FindAllStringSubmatchIndex(joined, -1)
	for _, span := range spans {
		// 数字边界的相邻字符可能属于上一行或下一行，不能把该行附带遮盖。
		if span[2] >= 0 {
			span[0], span[1] = span[2], span[3]
		}
	}
	var masks []image.Rectangle
	for _, line := range lines {
		for len(spans) > 0 && spans[0][1] <= line.start {
			spans = spans[1:]
		}
		if len(spans) > 0 && spans[0][0] < line.end || imageSensitiveText.MatchString(joined[line.start:line.end]) {
			masks = append(masks, line.box.Inset(-3).Intersect(bounds))
		}
	}
	return masks, nil
}

// tesseractWordBox 用途 校验工具输出的坐标类型及实际图片范围。
// 参数 coords、bounds 为横纵像素、宽高和原图范围。
// 返回值 可直接绘制或为空的矩形。
func tesseractWordBox(coords []string, bounds image.Rectangle) image.Rectangle {
	var values [4]int
	for i, value := range coords {
		number, err := strconv.Atoi(value)
		if err != nil || number < 0 || number > max(bounds.Dx(), bounds.Dy()) {
			return image.Rectangle{}
		}
		values[i] = number
	}
	x, y, w, h := values[0], values[1], values[2], values[3]
	return image.Rect(x, y, x+w, y+h).Intersect(bounds)
}
