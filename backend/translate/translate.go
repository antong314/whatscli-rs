package translate

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	llama "github.com/tcpipuk/llama-go"
)

type Translator struct {
	model   *llama.Model
	ctx     *llama.Context
	mu      sync.Mutex
	dialect string
	ready   bool
}

// New creates a Translator. Call Init to load the model.
func New(dialect string) *Translator {
	if dialect == "" {
		dialect = "es-CR"
	}
	return &Translator{dialect: dialect}
}

// Init downloads the model if needed and loads it. The progress callback
// reports download progress (only called when a download is required).
func (t *Translator) Init(modelPath string, progress ProgressFunc) error {
	if modelPath == "" {
		modelPath = GetDefaultModelPath()
	}
	if !ModelExists(modelPath) {
		if err := DownloadModel(modelPath, progress); err != nil {
			return err
		}
	}
	model, err := loadModel(modelPath)
	if err != nil {
		return err
	}
	ctx, err := newContext(model)
	if err != nil {
		model.Close()
		return err
	}
	t.model = model
	t.ctx = ctx
	t.ready = true
	return nil
}

func (t *Translator) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ready = false
	if t.ctx != nil {
		t.ctx.Close()
		t.ctx = nil
	}
	if t.model != nil {
		t.model.Close()
		t.model = nil
	}
}

func (t *Translator) IsReady() bool {
	return t.ready
}

func (t *Translator) Dialect() string {
	return t.dialect
}

// Translate translates text from sourceLangCode to targetLangCode.
// Language codes should be ISO 639-1 or regional (e.g. "es", "es-CR", "en").
func (t *Translator) Translate(text, sourceLangCode, targetLangCode string) (string, error) {
	if !t.ready {
		return "", fmt.Errorf("translator not initialized")
	}

	prompt := buildPrompt(text, sourceLangCode, targetLangCode, t.dialect)

	t.mu.Lock()
	defer t.mu.Unlock()

	options := []llama.GenerateOption{
		llama.WithMaxTokens(512),
		// Translation is not a creative-writing task. Greedy decoding keeps
		// identical messages stable and, more importantly, avoids the model
		// occasionally volunteering several equally valid alternatives.
		llama.WithTemperature(0),
	}

	result, err := t.ctx.Generate(prompt, options...)
	if err != nil {
		return "", fmt.Errorf("inference: %w", err)
	}

	return cleanTranslationOutput(text, result), nil
}

// TranslateToEnglish is a convenience wrapper for translating to English.
func (t *Translator) TranslateToEnglish(text, sourceLangCode string) (string, error) {
	return t.Translate(text, sourceLangCode, "en")
}

// TranslateFromEnglish translates English text to the target language.
func (t *Translator) TranslateFromEnglish(text, targetLangCode string) (string, error) {
	return t.Translate(text, "en", targetLangCode)
}

func buildPrompt(text, srcCode, tgtCode, dialect string) string {
	srcCode = resolveDialect(srcCode, dialect)
	tgtCode = resolveDialect(tgtCode, dialect)

	srcName := dialectLanguageName(srcCode)
	tgtName := dialectLanguageName(tgtCode)

	var extra string
	if srcCode == "es-CR" || tgtCode == "es-CR" {
		if tgtCode == "es-CR" {
			extra = "Your goal is to produce natural Costa Rican Spanish, using local expressions, " +
				"vocabulary, and phrasing typical of Costa Rica rather than generic or Castilian Spanish.\n"
		} else {
			extra = "Your goal is to accurately convey the meaning and nuances of the original " +
				srcName + " text, preserving the intent of local expressions and slang " +
				"(e.g. 'mae', 'pura vida', 'tuanis', 'diay'), while producing natural " + tgtName + ".\n"
		}
	} else {
		extra = "Your goal is to accurately convey the meaning and nuances of the original " +
			srcName + " text while adhering to " + tgtName + " grammar, vocabulary, and cultural sensitivities.\n"
	}

	body := fmt.Sprintf(
		"You are a professional %s (%s) to %s (%s) translator.\n%s"+
			"Produce exactly one best %s translation, without alternatives, variants, lists, "+
			"the source text, explanations, or commentary. Preserve the source's line and paragraph structure. "+
			"Please translate the following %s text into %s:\n\n\n%s",
		srcName, srcCode, tgtName, tgtCode,
		extra,
		tgtName, srcName, tgtName,
		strings.TrimSpace(text),
	)
	return "<start_of_turn>user\n" + body + "<end_of_turn>\n<start_of_turn>model\n"
}

func isSingleLine(text string) bool {
	return !strings.ContainsAny(strings.TrimSpace(text), "\r\n")
}

// minTranslationRatio is the shortest a complete translation can plausibly
// be, as a share of its source's length. Spanish, English and Russian stay
// well within a factor of two of each other.
const minTranslationRatio = 0.5

// cleanTranslationOutput is the trust boundary between the model and
// WhatsApp. For a one-line source the result is one line, but TranslateGemma
// puts newlines in two different situations:
//
//   - it splits a long run-on message at sentence breaks, so the following
//     lines are the rest of the translation ("Hi Anton, good afternoon.\n
//     Anton, I'm going to be a little late…"), and
//   - it occasionally follows a complete translation with alternatives
//     ("Cuando te sea posible.\nCuando tengas tiempo.\n…").
//
// A complete translation is at least about half as long as its source, so
// lines are kept and joined only until the output reaches that length; any
// line after that is an alternative and is dropped.
func cleanTranslationOutput(source, output string) string {
	output = strings.TrimSpace(output)
	if !isSingleLine(source) {
		return output
	}
	needed := int(float64(utf8.RuneCountInString(strings.TrimSpace(source))) * minTranslationRatio)
	var kept []string
	length := 0
	for _, line := range strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(kept) > 0 && length >= needed {
			break
		}
		kept = append(kept, line)
		length += utf8.RuneCountInString(line)
	}
	return strings.Join(kept, " ")
}

// LooksTruncated reports whether a stored translation is far too short for
// its source, as happened while generation stopped at the model's first
// newline. Short messages are exempt because their length ratios vary.
func LooksTruncated(source, translation string) bool {
	source = strings.TrimSpace(source)
	sourceLen := utf8.RuneCountInString(source)
	if sourceLen < 40 {
		return false
	}
	return float64(utf8.RuneCountInString(strings.TrimSpace(translation))) < float64(sourceLen)*minTranslationRatio
}

// resolveDialect upgrades a bare ISO code to the configured dialect when the
// base language matches.
func resolveDialect(code, dialect string) string {
	if strings.IndexByte(code, '-') >= 0 {
		return code
	}
	return ISOToDialectCode(code, dialect)
}
