package memory

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
	"github.com/Pi-in-Go/PiG/internal/codingagent"
)

func userMsg(text string) agent.AgentMessage {
	return agent.AgentMessage{
		User: &agent.UserMessage{Role: agent.RoleUser, Content: ai.UserText(text)},
	}
}

func asstTextMsg(text string) agent.AgentMessage {
	return agent.AgentMessage{
		Assistant: &agent.AssistantMessage{
			Role:    agent.RoleAssistant,
			Content: []ai.AssistantContentBlock{ai.TextContent{Text: text}},
		},
	}
}

func asstWriteToolMsg(path string) agent.AgentMessage {
	return agent.AgentMessage{
		Assistant: &agent.AssistantMessage{
			Role: agent.RoleAssistant,
			Content: []ai.AssistantContentBlock{
				ai.ToolCall{ID: "tc_1", Name: "write", Arguments: ai.JsonObject{"path": path}},
			},
		},
	}
}

func TestExtractorSkipsWhenMainAgentWroteMemory(t *testing.T) {
	memDir := filepath.Join(t.TempDir(), "memory")
	store := NewStore(memDir)
	ext := NewExtractor(store)

	calls := 0
	completer := ExtractCompleterFunc(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return `{"skip": true}`, nil
	})

	msgs := []agent.AgentMessage{
		userMsg("remember I prefer short Go functions"),
		asstWriteToolMsg(filepath.Join(memDir, "style.md")),
	}
	res, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !res.Skipped || res.SkipReason != "manual_memory_write" {
		t.Fatalf("expected skip manual_memory_write, got %+v", res)
	}
	if calls != 0 {
		t.Fatalf("expected 0 LLM calls when main agent already wrote memory, got %d", calls)
	}
}

func TestExtractorTracksProjectedTurns(t *testing.T) {
	s := codingagent.NewSession("project", t.TempDir())
	store := NewStore(t.TempDir())
	ext := NewExtractor(store)
	add := func(m agent.AgentMessage) string {
		t.Helper()
		id, err := s.AppendMessage(m)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	extract := func(want, exclude string) {
		t.Helper()
		var prompt string
		result, err := ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(_ context.Context, _, text string) (string, error) {
			prompt = text
			return `{"skip":true}`, nil
		}))
		if err != nil || result.SkipReason != "nothing_to_save" || !strings.Contains(prompt, want) || (exclude != "" && strings.Contains(prompt, exclude)) {
			t.Fatalf("extraction = %+v, %v, prompt %q", result, err, prompt)
		}
	}

	for range 4 {
		add(userMsg("earlier request"))
		add(asstTextMsg("earlier response"))
	}
	keep := add(userMsg("kept request"))
	add(asstTextMsg("kept answer"))
	if _, err := s.AppendUsage("memory", "test", "test", ai.Usage{}, "notes"); err != nil {
		t.Fatal(err)
	}
	extract("kept answer", "")
	fork, err := s.AppendCompaction("earlier summary", keep, 100, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	add(userMsg("new request"))
	add(asstTextMsg("new answer"))
	extract("new request", "kept request")
	add(userMsg("next request"))
	add(asstTextMsg("next answer"))
	extract("next request", "new request")

	// The fork has exactly the same length but none of the latest turn IDs.
	if err := s.SetLeafID(&fork); err != nil {
		t.Fatal(err)
	}
	edited := add(userMsg("private detail"))
	add(asstTextMsg("first reply"))
	add(userMsg("fork request"))
	add(asstTextMsg("fork reply"))
	extract("fork request", "next request")
	if _, err := s.AppendContextEdit(edited, nil); err != nil {
		t.Fatal(err)
	}
	// The last covered message still exists. Re-evaluate only visible text.
	extract("fork request", "private detail")

	add(userMsg("save this"))
	add(asstWriteToolMsg(filepath.Join(store.Dir, "manual.md")))
	res, err := ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		t.Fatal("manual write triggered automatic extraction")
		return "", nil
	}))
	if err != nil || res.SkipReason != "manual_memory_write" {
		t.Fatalf("manual write = %+v, %v", res, err)
	}
	add(userMsg("retry this request"))
	add(asstTextMsg("retry reply"))
	_, err = ext.ExtractProjection(t.Context(), s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		return "malformed", nil
	}))
	if err == nil {
		t.Fatal("invalid extraction was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = ext.ExtractProjection(ctx, s.BuildSessionProjectionView(), ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
		cancel()
		return `{"memories":[{"filename":"late.md","body":"cancelled"}]}`, nil
	}))
	if err != context.Canceled {
		t.Fatalf("cancelled extraction error = %v", err)
	}
	if topics, err := store.ScanTopicFiles(); err != nil || len(topics) > 0 {
		t.Fatalf("unexpected writes after cancellation: %v, %v", topics, err)
	}
	extract("retry this request", "save this")
}

func TestExtractorPersistsTopicsAndUpdatesIndexIdempotently(t *testing.T) {
	memDir := filepath.Join(t.TempDir(), "memory")
	store := NewStore(memDir)
	ext := NewExtractor(store)

	calls := 0
	completer := ExtractCompleterFunc(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return "```json\n" + `{
			"memories": [{
				"filename": "go_style.md",
				"name": "Go Style",
				"type": "feedback",
				"description": "Keep Go helpers concise and idiomatic",
				"body": "Avoid unnecessary abstractions and run go vet."
			}]
		}` + "\n```", nil
	})

	msgs := []agent.AgentMessage{
		userMsg("Please keep Go code concise and run go vet"),
		asstTextMsg("Understood, I will keep helpers concise and run go vet."),
	}
	res, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("first Extract: %v", err)
	}
	if res.Skipped || len(res.WrittenFiles) != 1 || calls != 1 {
		t.Fatalf("unexpected first extract result: res=%+v calls=%d", res, calls)
	}

	// Second call with no new messages must be skipped by cursor.
	res2, err := ext.Extract(t.Context(), msgs, completer)
	if err != nil {
		t.Fatalf("second Extract: %v", err)
	}
	if !res2.Skipped || res2.SkipReason != "too_few_messages" || calls != 1 {
		t.Fatalf("expected cursor skip on second pass, got res=%+v calls=%d", res2, calls)
	}

	// Verify MEMORY.md and topic file contents.
	ep, ok, err := store.ReadEntrypoint()
	if err != nil || !ok {
		t.Fatalf("ReadEntrypoint: ok=%v err=%v", ok, err)
	}
	if strings.Count(ep.Content, "(go_style.md)") != 1 {
		t.Fatalf("expected single index link for go_style.md, got:\n%s", ep.Content)
	}

	// Updating the same topic file must upsert the index line rather than duplicating it.
	msgs = append(msgs, userMsg("also avoid any fluff"), asstTextMsg("Got it."))
	if _, err := ext.Extract(t.Context(), msgs, completer); err != nil {
		t.Fatalf("third Extract: %v", err)
	}
	ep2, _, _ := store.ReadEntrypoint()
	if strings.Count(ep2.Content, "(go_style.md)") != 1 {
		t.Fatalf("expected idempotent upsert in MEMORY.md, got:\n%s", ep2.Content)
	}
}

func TestExtractorKeepsFullIndex(t *testing.T) {
	for _, tc := range []struct{ name, prefix string }{
		{"lines", strings.Repeat("- line\n", MaxEntrypointLines)},
		{"bytes", strings.Repeat("x", MaxEntrypointBytes) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			prefix := tc.prefix + "- [Keep](keep.md)\n"
			if err := store.WriteEntrypoint(prefix + "- [Old](topic.md)\n"); err != nil {
				t.Fatal(err)
			}
			msgs := []agent.AgentMessage{userMsg("remember this"), asstTextMsg("okay")}
			_, err := NewExtractor(store).Extract(t.Context(), msgs, ExtractCompleterFunc(func(_ context.Context, _, prompt string) (string, error) {
				if !strings.Contains(prompt, "> WARNING:") || strings.Contains(prompt, "keep.md") {
					t.Fatal("expected a truncated prompt only")
				}
				return `{"memories":[{"filename":"topic.md","name":"New","body":"updated"},{"filename":"extra.md","body":"added"}]}`, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(store.EntrypointPath())
			if err != nil || string(got) != prefix+"- [New](topic.md)\n- [extra](extra.md)\n" {
				t.Fatalf("index lost content or duplicated the updated link: %v", err)
			}
		})
	}
}

func TestExtractorRejectsDelayedWrites(t *testing.T) {
	for _, change := range []string{"edit", "create", "delete", "index"} {
		t.Run(change, func(t *testing.T) {
			store := NewStore(t.TempDir())
			topic := filepath.Join(store.Dir, "topic.md")
			index := "- [Topic](topic.md)\n"
			if err := store.WriteEntrypoint(index); err != nil {
				t.Fatal(err)
			}
			if change != "create" {
				if _, err := store.WriteTopic("topic.md", "original"); err != nil {
					t.Fatal(err)
				}
			}
			ext := NewExtractor(store)
			msgs := []agent.AgentMessage{userMsg("remember this"), asstTextMsg("okay")}
			wantTopic := "original"
			res, err := ext.Extract(t.Context(), msgs, ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
				var err error
				switch change {
				case "edit":
					// Neither the file size nor the timestamp identifies the content.
					info, err := os.Stat(topic)
					if err != nil {
						t.Fatal(err)
					}
					wantTopic = "new text"
					if err := os.WriteFile(topic, []byte(wantTopic), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(topic, info.ModTime(), info.ModTime()); err != nil {
						t.Fatal(err)
					}
				case "create":
					wantTopic = "new text"
					err = os.WriteFile(topic, []byte(wantTopic), 0600)
				case "delete":
					err = os.Remove(topic)
				case "index":
					index += "# Manual change\n"
					err = store.WriteEntrypoint(index)
				}
				if err != nil {
					t.Fatal(err)
				}
				return `{"memories":[{"filename":"other.md","body":"first"},{"filename":"topic","body":"stale"}]}`, nil
			}))
			if err != nil || !res.Skipped || res.SkipReason != "memory_changed" || len(res.WrittenFiles) != 0 {
				t.Errorf("delayed result = %+v, %v", res, err)
			}
			if _, err := os.Stat(filepath.Join(store.Dir, "other.md")); !os.IsNotExist(err) {
				t.Error("wrote part of a stale batch")
			}
			if got, err := os.ReadFile(store.EntrypointPath()); err != nil || string(got) != index {
				t.Errorf("index changed: %q, %v", got, err)
			}
			got, err := os.ReadFile(topic)
			if change == "delete" {
				if !os.IsNotExist(err) {
					t.Error("deleted topic was recreated")
				}
			} else if err != nil || string(got) != wantTopic {
				t.Errorf("topic changed: %q, %v", got, err)
			}
			res, err = ext.Extract(t.Context(), msgs, ExtractCompleterFunc(func(context.Context, string, string) (string, error) {
				return `{"memories":[{"filename":"retry.md","body":"fresh"}]}`, nil
			}))
			if err != nil || len(res.WrittenFiles) != 1 {
				t.Errorf("could not retry the same turns: %+v, %v", res, err)
			}
		})
	}
}

func TestApplyExtractedMemoriesRejectsUnreadableIndex(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := os.Mkdir(store.EntrypointPath(), 0700); err != nil {
		t.Fatal(err)
	}
	written, err := ApplyExtractedMemories(store, []ExtractedMemory{{Filename: "new.md", Body: "new"}})
	if err == nil || len(written) != 0 {
		t.Fatalf("unreadable index: written %v, error %v", written, err)
	}
	if _, err := os.Stat(filepath.Join(store.Dir, "new.md")); !os.IsNotExist(err) {
		t.Fatal("wrote a topic without reading the index")
	}
}

func TestExtractorRespectsDeletionOutsideManifest(t *testing.T) {
	store := NewStore(t.TempDir())
	old, err := store.WriteTopic("old.md", "keep until deleted")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	for i := range MaxMemoryFiles {
		if err := os.WriteFile(filepath.Join(store.Dir, strconv.Itoa(i)+".md"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	msgs := []agent.AgentMessage{userMsg("remember this"), asstTextMsg("okay")}
	res, err := NewExtractor(store).Extract(t.Context(), msgs, ExtractCompleterFunc(func(_ context.Context, _, prompt string) (string, error) {
		if strings.Contains(prompt, "old.md") {
			t.Fatal("old topic appeared in capped manifest")
		}
		return `{"memories":[{"filename":"old.md","body":"stale"}]}`, os.Remove(old)
	}))
	if err != nil || res.SkipReason != "memory_changed" {
		t.Fatalf("delayed result = %+v, %v", res, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("recreated a deleted topic outside the manifest")
	}
}

func TestExtractorsShareProject(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// Let both sessions see the empty project before either model responds.
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	type outcome struct {
		name string
		res  ExtractResult
		err  error
	}
	done := make(chan outcome, 2)
	for _, name := range []string{"one", "two"} {
		go func() {
			ext := NewExtractor(NewStore(dir))
			msgs := []agent.AgentMessage{userMsg(name), asstTextMsg("okay")}
			res, err := ext.Extract(ctx, msgs, ExtractCompleterFunc(func(ctx context.Context, _, _ string) (string, error) {
				ready <- struct{}{}
				select {
				case <-release:
					return `{"memories":[{"filename":"` + name + `.md","body":"` + name + `"}]}`, nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}))
			done <- outcome{name, res, err}
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("model calls did not overlap")
		}
	}
	close(release)
	first, second := <-done, <-done
	if first.res.Skipped {
		first, second = second, first
	}
	if first.err != nil || len(first.res.WrittenFiles) != 1 || second.err != nil || second.res.SkipReason != "memory_changed" {
		t.Fatalf("unexpected results: %+v, %+v", first, second)
	}
	index, err := os.ReadFile(filepath.Join(dir, EntrypointName))
	if err != nil || string(index) != "- ["+first.name+"]("+first.name+".md)\n" {
		t.Fatalf("index: %q, %v", index, err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, first.name+".md")); err != nil || !strings.HasSuffix(string(body), "\n\n"+first.name+"\n") {
		t.Fatalf("topic: %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dir, second.name+".md")); !os.IsNotExist(err) {
		t.Fatal("stale session wrote an unindexed topic")
	}
}
