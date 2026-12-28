package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/coding"
	"github.com/Pi-in-Go/PiG/internal/imageprocessing"
	"github.com/Pi-in-Go/PiG/internal/jsstring"
)

const attachmentsStart = "\n\n<attachments>\n"
const attachmentsEnd = "</attachments>"

func splitAttachments(text string) (string, string) {
	body, tail, ok := strings.Cut(text, attachmentsStart)
	if ok && strings.HasSuffix(tail, attachmentsEnd) && strings.HasPrefix(tail, "<file name=") {
		return body, strings.TrimSuffix(tail, attachmentsEnd)
	}
	return text, ""
}

type upload struct {
	relative string // Set only by readWorkspaceFile, never decoded from browser input.
	Name     string `json:"name"`
	Data     []byte `json:"data"` // base64 on the wire
}

type promptInput struct {
	ShellPermission   string      `json:"shellPermission,omitempty"`
	RunID             string      `json:"runId,omitempty"`
	StreamingBehavior string      `json:"streamingBehavior,omitempty"`
	References        []reference `json:"references"`
	Message           string      `json:"message"`
	Attachments       []upload    `json:"attachments"`
}

// Keep the CLI's <file> convention without staging browser uploads on disk.
// The submitted name is a label, never a path to open on the host.
func (in promptInput) prepare(vision, plan bool) (string, []ai.ImageContent, error) {
	if len(in.Attachments) > 8 {
		return "", nil, errors.New("最多添加 8 个附件")
	}
	command := strings.HasPrefix(jsstring.Trim(in.Message), "/")
	if command && len(in.Attachments) > 0 {
		return "", nil, errors.New("请将附件和斜杠指令分开发送")
	}
	text := in.Message
	if strings.TrimSpace(text) == "" {
		if len(in.Attachments) == 0 {
			return "", nil, errors.New("empty message")
		}
		text = "请查看附件。"
	}
	if plan && !command {
		text += "\n\n[本轮为计划模式。只进行只读调查，通过 exit_plan_mode 的 plan 参数提交完整 Markdown 计划，批准后才能实施。如未加载工具，可用 tool_search 搜索。]"
	}
	if len(in.Attachments) == 0 {
		return text, nil, nil
	}
	var images []ai.ImageContent
	var files strings.Builder
	total := 0
	for _, file := range in.Attachments {
		total += len(file.Data)
		if total > 8<<20 {
			return "", nil, errors.New("附件合计不能超过 8 MiB")
		}
		if file.Name == "" || strings.ContainsAny(file.Name, "\\/\x00\r\n") || len(file.Name) > 1024 {
			return "", nil, errors.New("附件名称无效")
		}
		if file.relative != "" {
			file.Name = file.relative
		}
		fmt.Fprintf(&files, "<file name=\"%s\">", html.EscapeString(file.Name))
		if mime := imageprocessing.DetectSupportedImageMimeType(file.Data); mime != "" {
			if !vision {
				return "", nil, errors.New("当前模型不支持图片，请切换模型或移除图片")
			}
			data, kind, hint, err := imageprocessing.PrepareCLIImageAttachment(file.Data, mime)
			if err != nil {
				return "", nil, fmt.Errorf("无法读取图片 %s", file.Name)
			}
			images = append(images, ai.ImageContent{MimeType: kind, Data: base64.StdEncoding.EncodeToString(data)})
			files.WriteString(hint)
		} else {
			if len(file.Data) > 256<<10 || !utf8.Valid(file.Data) || bytes.IndexByte(file.Data, 0) >= 0 {
				return "", nil, fmt.Errorf("%s 仅支持图片和 256 KiB 以内的 UTF-8 文本", file.Name)
			}
			files.WriteByte('\n')
			files.WriteString(strings.TrimPrefix(string(file.Data), "\ufeff"))
			files.WriteByte('\n')
		}
		files.WriteString("</file>\n")
	}
	return text + attachmentsStart + files.String() + attachmentsEnd, images, nil
}

func (a *app) prompt(w http.ResponseWriter, r *http.Request) {
	var in promptInput
	if !decodeLimited(w, r, &in, 14) {
		return
	}
	a.mu.Lock()
	if id := r.Header.Get("X-Hiro-Transcript"); id != "" && id != a.TranscriptID {
		a.mu.Unlock()
		accepted(w, errBusy)
		return
	}
	vision, plan := a.Model.Images, a.Mode == "plan"
	a.mu.Unlock()
	if in.StreamingBehavior != "" || in.RunID != "" {
		a.queuePrompt(w, r, in)
		return
	}
	if a.dispatchBash(w, r, in) {
		return
	}
	if err := a.resolveReferences(r.Context(), &in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	text, images, err := in.prepare(vision, plan)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if a.dispatchCommand(w, r, text) {
		return
	}
	accepted(w, a.startRequest(r, "prompt", func(ctx context.Context, s *coding.Session) error {
		if strings.HasPrefix(text, "/") {
			a.labelCommand(s, text)
		}
		return s.Prompt(ctx, text, &coding.PromptOptions{Images: images})
	}))
}

// Keep a reference to the immutable message payload, never the upload path.
// Snapshots only include labels. A row index is valid within one transcript.
type attachmentImage struct {
	Name string `json:"name,omitempty"`
	data string
}

// prepare wraps text files in newlines. Images contain at most a one-line
// conversion or size hint of each kind. Only associate unambiguous labels.
var imageLabel = regexp.MustCompile(`(?m)^<file name="([^"\n]*)">(?:\[Image[^<\n]*\]\n?){0,2}</file>\n?`)

func describeAttachments(attached string, images []attachmentImage) string {
	if len(images) == 0 {
		return imageLabel.ReplaceAllString(attached, "图片不可用 · $1\n")
	}
	matches := imageLabel.FindAllStringSubmatch(attached, len(images)+1)
	if len(matches) != len(images) {
		return attached
	}
	for i, match := range matches {
		images[i].Name = html.UnescapeString(match[1])
	}
	return imageLabel.ReplaceAllString(attached, "")
}

func (a *app) attachmentImage(w http.ResponseWriter, r *http.Request) {
	row, rowErr := strconv.Atoi(r.PathValue("row"))
	index, indexErr := strconv.Atoi(r.PathValue("index"))
	a.mu.Lock()
	if r.Header.Get("X-Hiro-Session") != a.SessionID || r.Header.Get("X-Hiro-Transcript") != a.TranscriptID || a.TranscriptID == "" {
		a.mu.Unlock()
		http.Error(w, errBusy.Error(), http.StatusConflict)
		return
	}
	if rowErr != nil || indexErr != nil || row < 0 || row >= len(a.history) || index < 0 || index >= len(a.history[row].Images) {
		a.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	data := a.history[row].Images[index].data
	a.mu.Unlock()
	if len(data) > base64.StdEncoding.EncodedLen(8<<20) {
		http.Error(w, "图片过大", http.StatusRequestEntityTooLarge)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	mime := imageprocessing.DetectSupportedImageMimeType(raw)
	if err != nil || mime == "" {
		http.Error(w, "图片不可用", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", mime)
	_, _ = w.Write(raw)
}
