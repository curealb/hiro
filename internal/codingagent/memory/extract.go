package memory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/pilock"
	"github.com/Pi-in-Go/PiG/internal/sessionentry"
)

// ExtractedMemory is one durable memory item produced by the extraction model.
type ExtractedMemory struct {
	Filename    string     `json:"filename"`
	Name        string     `json:"name"`
	Type        MemoryType `json:"type"`
	Description string     `json:"description"`
	Body        string     `json:"body"`
}

// ExtractResult summarizes one incremental memory extraction pass.
type ExtractResult struct {
	Skipped      bool
	SkipReason   string
	WrittenFiles []string
	Examined     int
}

// ExtractCompleter is the minimal LLM interface used by Extractor so callers
// and unit tests can plug in any model or mock without live API calls.
type ExtractCompleter interface {
	CompleteExtraction(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// ExtractCompleterFunc adapts a plain function to ExtractCompleter.
type ExtractCompleterFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error)

func (f ExtractCompleterFunc) CompleteExtraction(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	return f(ctx, systemPrompt, userPrompt)
}

const extractionSystemPrompt = `You extract durable cross-session memories from a coding conversation.
Only save facts worth remembering in future sessions: user preferences, recurring feedback/corrections, non-obvious project constraints, or external references.
Do NOT save ephemeral task progress, code diffs, or facts already obvious from reading the repo.

Respond with ONLY valid JSON matching one of:
{"skip": true}
or
{"memories": [{"filename": "topic_slug.md", "name": "Short title", "type": "user|feedback|project|reference", "description": "One-line summary under 120 chars", "body": "Concise markdown body"}]}`

// HasManualMemoryWrite reports whether any assistant message in messages already
// wrote or edited a file inside memoryDir. Mirrors Claude Code's mutual exclusion
// rule in src/services/extractMemories/extractMemories.ts so background extraction
// does not duplicate memories the main agent just saved itself.
func HasManualMemoryWrite(messages []agent.AgentMessage, memoryDir string) bool {
	if strings.TrimSpace(memoryDir) == "" {
		return false
	}
	cleanDir := filepath.Clean(memoryDir)
	prefix := cleanDir + string(filepath.Separator)

	for _, msg := range messages {
		if msg.Assistant == nil {
			continue
		}
		for _, block := range msg.Assistant.Content {
			tc, ok := block.(ai.ToolCall)
			if !ok {
				continue
			}
			if tc.Name != "write" && tc.Name != "edit" {
				continue
			}
			rawPath, _ := tc.Arguments["path"].(string)
			if rawPath == "" {
				continue
			}
			cleaned := filepath.Clean(rawPath)
			if cleaned == cleanDir || strings.HasPrefix(cleaned, prefix) {
				return true
			}
		}
	}
	return false
}

// BuildExtractionPrompt assembles the existing MEMORY.md index, topic manifest,
// and new conversation slice into a single extraction prompt.
func BuildExtractionPrompt(store *Store, newMessages []agent.AgentMessage) (string, error) {
	return buildExtractionPrompt(store, newMessages, nil)
}

func buildExtractionPrompt(store *Store, newMessages []agent.AgentMessage, versions memoryVersions) (string, error) {
	var b strings.Builder
	if store != nil {
		raw, err := store.readEntrypoint()
		if err != nil {
			return "", err
		}
		if versions != nil && raw != nil {
			sum := sha256.Sum256(raw)
			versions[store.EntrypointPath()] = sum[:]
		}
		if ep := TruncateEntrypointContent(string(raw)); ep.Content != "" {
			b.WriteString("<existing_memory_index>\n")
			b.WriteString(ep.Content)
			b.WriteString("\n</existing_memory_index>\n\n")
		}
		headers, err := store.scanTopicFiles(versions)
		if err != nil {
			return "", err
		}
		if len(headers) > 0 {
			b.WriteString("<existing_topic_files>\n")
			b.WriteString(FormatMemoryManifest(headers))
			b.WriteString("\n</existing_topic_files>\n\n")
		}
	}

	b.WriteString("<recent_conversation>\n")
	for _, msg := range newMessages {
		switch {
		case msg.User != nil:
			if text := extractUserText(msg.User); text != "" {
				fmt.Fprintf(&b, "[User]: %s\n", text)
			}
		case msg.Assistant != nil:
			if text := extractAssistantText(msg.Assistant); text != "" {
				fmt.Fprintf(&b, "[Assistant]: %s\n", text)
			}
		}
	}
	b.WriteString("</recent_conversation>\n\nExtract any durable memories as JSON, or {\"skip\": true} if nothing is worth persisting.")
	return b.String(), nil
}

type extractionPayload struct {
	Skip     bool              `json:"skip"`
	Memories []ExtractedMemory `json:"memories"`
}

// ParseExtractionResponse parses the JSON response (allowing optional ```json fences).
func ParseExtractionResponse(raw string) ([]ExtractedMemory, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		if idx := strings.IndexByte(cleaned, '\n'); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		cleaned = strings.TrimSuffix(strings.TrimSpace(cleaned), "```")
		cleaned = strings.TrimSpace(cleaned)
	}
	var payload extractionPayload
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return nil, fmt.Errorf("memory: parse extraction JSON: %w", err)
	}
	if payload.Skip || len(payload.Memories) == 0 {
		return nil, nil
	}
	return payload.Memories, nil
}

// ApplyExtractedMemories writes each extracted memory as a YAML-frontmatter topic
// file and updates MEMORY.md without duplicating existing index links.
func ApplyExtractedMemories(store *Store, items []ExtractedMemory) ([]string, error) {
	return applyExtractedMemories(context.Background(), store, items, nil)
}

func applyExtractedMemories(ctx context.Context, store *Store, items []ExtractedMemory, before memoryVersions) ([]string, error) {
	if store == nil || len(items) == 0 {
		return nil, nil
	}
	// Different sessions can share a project. Serialize only validation and
	// writes, never the model call.
	if err := store.EnsureDir(); err != nil {
		return nil, err
	}
	lock, err := pilock.Acquire(ctx, store.Dir)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	raw, err := store.readEntrypoint()
	if err != nil {
		return nil, err
	}
	if before != nil {
		expected, existed := before[store.EntrypointPath()]
		sum := sha256.Sum256(raw)
		if existed != (raw != nil) || existed && !slices.Equal(sum[:], expected) {
			return nil, errMemoryChanged
		}
	}

	var indexLines []string
	if len(raw) != 0 {
		indexLines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	// Validate every destination before writing the first topic. Multiple
	// entries for one path retain the last body and a single index link.
	var paths []string
	updates := make(map[string]string)
	for _, item := range items {
		filename := strings.TrimSpace(item.Filename)
		body := strings.TrimSpace(item.Body)
		if filename == "" || body == "" {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(filename), ".md") {
			filename += ".md"
		}
		filename = filepath.Clean(filename)
		path, err := store.topicPath(filename)
		if err != nil {
			return nil, err
		}
		if _, seen := updates[path]; !seen {
			if err := before.check(path); err != nil {
				return nil, err
			}
			paths = append(paths, path)
		}
		memType := ParseMemoryType(string(item.Type))
		if memType == "" {
			memType = MemoryTypeProject
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(filename), ".md")
		}
		desc := strings.TrimSpace(item.Description)
		updates[path] = fmt.Sprintf("---\nname: %s\ndescription: %s\ntype: %s\n---\n\n%s\n", name, desc, memType, body)

		linkTarget := filepath.ToSlash(filename)
		entryLine := fmt.Sprintf("- [%s](%s) — %s", name, linkTarget, desc)
		if desc == "" {
			entryLine = fmt.Sprintf("- [%s](%s)", name, linkTarget)
		}
		indexLines = upsertIndexLine(indexLines, linkTarget, entryLine)
	}

	if err := lock.Check(); err != nil {
		return nil, err
	}
	for i, path := range paths {
		if err := writeTopic(path, updates[path], before); err != nil {
			return paths[:i], err
		}
	}
	if len(paths) > 0 {
		index := strings.Join(indexLines, "\n") + "\n"
		return paths, writeFileChecked(store.EntrypointPath(), []byte(index), before)
	}
	return nil, nil
}

func upsertIndexLine(lines []string, linkTarget, newLine string) []string {
	needle := "(" + linkTarget + ")"
	for i, line := range lines {
		if strings.Contains(line, needle) {
			lines[i] = newLine
			return lines
		}
	}
	return append(lines, newLine)
}

// Extractor tracks an incremental message cursor and serializes extraction passes
// for a single session (mirrors the closure-scoped state in extractMemories.ts).
type Extractor struct {
	mu         sync.Mutex
	store      *Store
	cursor     extractionCursor
	inFlight   bool
	minNewMsgs int
}

type extractionCursor struct {
	index           int // For callers that supply messages without entry IDs.
	entryID, editID string
}

// Locate the previous user/assistant entry in the active projection. A
// compaction can move it even when the length stays the same. A missing
// anchor or changed context edit requires one pass over the visible branch.
func (c extractionCursor) next(p sessionentry.SessionProjection) (int, extractionCursor) {
	end := extractionCursor{index: len(p.Messages)}
	if p.Entries == nil {
		if c.index <= end.index {
			return c.index, end
		}
		return 0, end
	}
	end.editID = lastContextEdit(p)
	pos := end.index
	for _, entry := range slices.Backward(p.Entries) {
		if countVisibleTurns(entry.Messages) > 0 {
			id := entry.SourceEntry.Base().ID
			if end.entryID == "" {
				end.entryID = id
			}
			if id != "" && id == c.entryID && c.editID == end.editID {
				return pos, end
			}
		}
		pos -= len(entry.Messages)
	}
	return 0, end
}

// NewExtractor constructs an incremental memory extractor writing to store.
func NewExtractor(store *Store) *Extractor {
	return &Extractor{
		store:      store,
		minNewMsgs: 2,
	}
}

// ResetCursor resets the incremental scan cursor (e.g. after session reset or compaction).
func (e *Extractor) ResetCursor() {
	e.mu.Lock()
	e.cursor = extractionCursor{}
	e.mu.Unlock()
}

// Extract examines messages added since the last pass, skips if a pass is already
// running or if the main agent already wrote to the memory directory this turn,
// and otherwise invokes completer to extract and persist durable memories.
func (e *Extractor) Extract(ctx context.Context, messages []agent.AgentMessage, completer ExtractCompleter) (ExtractResult, error) {
	return e.ExtractProjection(ctx, sessionentry.SessionProjection{Messages: messages}, completer)
}

// ExtractProjection binds progress to the snapshot passed to the model, even
// when the model call appends usage to the session before returning.
func (e *Extractor) ExtractProjection(ctx context.Context, p sessionentry.SessionProjection, completer ExtractCompleter) (ExtractResult, error) {
	if e == nil || e.store == nil || completer == nil {
		return ExtractResult{Skipped: true, SkipReason: "unconfigured"}, nil
	}
	if err := ctx.Err(); err != nil {
		return ExtractResult{}, err
	}

	e.mu.Lock()
	if e.inFlight {
		e.mu.Unlock()
		return ExtractResult{Skipped: true, SkipReason: "in_flight"}, nil
	}
	start, next := e.cursor.next(p)
	delta := p.Messages[start:]
	if countVisibleTurns(delta) < e.minNewMsgs {
		e.mu.Unlock()
		return ExtractResult{Skipped: true, SkipReason: "too_few_messages", Examined: len(delta)}, nil
	}
	e.inFlight = true
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight = false
		e.mu.Unlock()
	}()

	if HasManualMemoryWrite(delta, e.store.Dir) {
		e.advanceCursor(next)
		return ExtractResult{Skipped: true, SkipReason: "manual_memory_write", Examined: len(delta)}, nil
	}

	versions := make(memoryVersions)
	prompt, err := buildExtractionPrompt(e.store, delta, versions)
	if err != nil {
		return ExtractResult{Examined: len(delta)}, err
	}
	raw, err := completer.CompleteExtraction(ctx, extractionSystemPrompt, prompt)
	if err != nil {
		return ExtractResult{Examined: len(delta)}, err
	}
	items, err := ParseExtractionResponse(raw)
	if err != nil {
		return ExtractResult{Examined: len(delta)}, err
	}
	if err := ctx.Err(); err != nil {
		return ExtractResult{Examined: len(delta)}, err
	}
	written, err := applyExtractedMemories(ctx, e.store, items, versions)
	if errors.Is(err, errMemoryChanged) && len(written) == 0 {
		// Reconsider these turns against fresh project memory next time.
		return ExtractResult{Skipped: true, SkipReason: "memory_changed", Examined: len(delta)}, nil
	}
	if err != nil {
		return ExtractResult{Examined: len(delta), WrittenFiles: written}, err
	}
	e.advanceCursor(next)
	return ExtractResult{
		Skipped:      len(written) == 0,
		SkipReason:   skipReasonIfEmpty(written),
		WrittenFiles: written,
		Examined:     len(delta),
	}, nil
}

func (e *Extractor) advanceCursor(next extractionCursor) {
	e.mu.Lock()
	e.cursor = next
	e.mu.Unlock()
}

func skipReasonIfEmpty(written []string) string {
	if len(written) == 0 {
		return "nothing_to_save"
	}
	return ""
}

func countVisibleTurns(messages []agent.AgentMessage) int {
	n := 0
	for _, m := range messages {
		if m.User != nil || m.Assistant != nil {
			n++
		}
	}
	return n
}

func extractUserText(u *agent.UserMessage) string {
	if u == nil {
		return ""
	}
	switch c := u.Content.(type) {
	case ai.UserText:
		return strings.TrimSpace(string(c))
	case ai.UserContentBlocks:
		var parts []string
		for _, block := range c {
			if tc, ok := block.(ai.TextContent); ok && strings.TrimSpace(tc.Text) != "" {
				parts = append(parts, strings.TrimSpace(tc.Text))
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func extractAssistantText(a *agent.AssistantMessage) string {
	if a == nil {
		return ""
	}
	var parts []string
	for _, block := range a.Content {
		if tc, ok := block.(ai.TextContent); ok && strings.TrimSpace(tc.Text) != "" {
			parts = append(parts, strings.TrimSpace(tc.Text))
		}
	}
	return strings.Join(parts, "\n")
}
