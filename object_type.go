package main

import (
	"mime"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
)

type objectFormat struct {
	label string
	icon  *ui.SVG
	color ui.Color
}

const fileOutline = `<path d="M6 3h8l4 4v14H6zM14 3v5h4"/>`

var (
	folderFormat  = newObjectFormat("目录", "#92600F", `<path d="M3 7V5h7l2 3h9v11H3z"/>`)
	pdfFormat     = newObjectFormat("PDF", "#B43C38", fileOutline+`<path d="m8.5 16 3-5 3 5m-4.9-1.6h3.8"/>`)
	wordFormat    = newObjectFormat("Word", "#245BB1", fileOutline+`<path d="m8.5 11 1.5 6 2-4 2 4 1.5-6"/>`)
	excelFormat   = newObjectFormat("Excel", "#23734E", `<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 10h18M3 14.5h18M10 10v9"/>`)
	slidesFormat  = newObjectFormat("PPT", "#B95228", `<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M12 17v4m-4 0h8m-8-8 3-4 2 2 3-3"/>`)
	imageFormat   = newObjectFormat("图片", "#14766C", `<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8" cy="9" r="1.3"/><path d="m4 16 4-3 3 2 4-5 5 5"/>`)
	videoFormat   = newObjectFormat("视频", "#6848AB", `<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m10 9 5 3-5 3z"/>`)
	audioFormat   = newObjectFormat("音频", "#953F77", `<path d="M9 17V6l11-2v11M9 9l11-2"/><ellipse cx="6" cy="17" rx="3" ry="2"/><ellipse cx="17" cy="15" rx="3" ry="2"/>`)
	archiveFormat = newObjectFormat("压缩包", "#85601D", `<rect x="5" y="3" width="14" height="18" rx="2"/><path d="M12 3v2m-2 2h2m0 2h2m-4 2h2m0 2h2m-2 0v2"/><rect x="10" y="15" width="4" height="3" rx="1"/>`)
	textFormat    = newObjectFormat("文本", "#4A647A", fileOutline+`<path d="M9 12h6m-6 4h6"/>`)
	fileFormat    = newObjectFormat("文件", "#596963", fileOutline)
)

// newObjectFormat prepares a native vector icon once for lists and preview dialogs.
func newObjectFormat(label, color, shapes string) objectFormat {
	return objectFormat{
		label: label,
		icon:  ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`)),
		color: ui.Hex(color),
	}
}

// format uses recognizable extensions first and MIME metadata for other object keys.
func (o Object) format() objectFormat {
	if o.Folder {
		return folderFormat
	}
	switch strings.ToLower(path.Ext(o.Key)) {
	case ".pdf":
		return pdfFormat
	case ".doc", ".docx", ".docm", ".dot", ".dotx", ".dotm":
		return wordFormat
	case ".xls", ".xlsx", ".xlsm", ".xlsb", ".xlt", ".xltx", ".xltm":
		return excelFormat
	case ".ppt", ".pptx", ".pptm", ".pps", ".ppsx", ".pot", ".potx":
		return slidesFormat
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".ico", ".tif", ".tiff", ".heic", ".heif", ".avif":
		return imageFormat
	case ".mp4", ".m4v", ".mov", ".avi", ".mkv", ".webm", ".wmv", ".mpeg", ".mpg", ".flv":
		return videoFormat
	case ".mp3", ".wav", ".m4a", ".aac", ".flac", ".ogg", ".opus", ".wma", ".aiff":
		return audioFormat
	case ".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".zst":
		return archiveFormat
	case ".txt", ".md", ".log", ".csv", ".tsv", ".json", ".jsonl", ".xml", ".html", ".htm", ".css", ".js", ".yaml", ".yml", ".toml", ".ini", ".conf", ".sql":
		return textFormat
	}
	mediaType, _, _ := mime.ParseMediaType(o.Type)
	switch mediaType {
	case "application/pdf", "application/x-pdf":
		return pdfFormat
	case "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/vnd.openxmlformats-officedocument.wordprocessingml.template", "application/vnd.ms-word.document.macroenabled.12":
		return wordFormat
	case "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "application/vnd.openxmlformats-officedocument.spreadsheetml.template", "application/vnd.ms-excel.sheet.macroenabled.12", "application/vnd.ms-excel.sheet.binary.macroenabled.12":
		return excelFormat
	case "application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "application/vnd.openxmlformats-officedocument.presentationml.slideshow", "application/vnd.ms-powerpoint.presentation.macroenabled.12":
		return slidesFormat
	case "application/zip", "application/x-zip-compressed", "application/gzip", "application/x-gzip", "application/x-7z-compressed", "application/vnd.rar", "application/x-rar-compressed", "application/x-tar", "application/x-bzip2", "application/x-xz", "application/zstd":
		return archiveFormat
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "application/javascript":
		return textFormat
	}
	switch {
	case strings.HasPrefix(mediaType, "image/"):
		return imageFormat
	case strings.HasPrefix(mediaType, "video/"):
		return videoFormat
	case strings.HasPrefix(mediaType, "audio/"):
		return audioFormat
	case strings.HasPrefix(mediaType, "text/"), strings.HasSuffix(mediaType, "+json"), strings.HasSuffix(mediaType, "+xml"):
		return textFormat
	default:
		return fileFormat
	}
}
