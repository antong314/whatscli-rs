package translate

import (
	"strings"
	"testing"
)

func TestCleanTranslationOutput_DropsAlternativesForSingleLineSource(t *testing.T) {
	const generated = "Cuando te sea posible.\n" +
		"Cuando tengas tiempo.\n" +
		"Cuando estés disponible.\n" +
		"Cuando te venga bien."

	if got, want := cleanTranslationOutput("whenever you are available", generated), "Cuando te sea posible."; got != want {
		t.Fatalf("cleanTranslationOutput() = %q, want %q", got, want)
	}
}

func TestCleanTranslationOutput_JoinsSentencesSplitAcrossLines(t *testing.T) {
	const source = "Hola buenas tardes Antón. Antón voy a llegar un poco más tarde a las 7:00 6:30 7:00 de la noche " +
		"voy de camino pero acá llevo el estéreo y necesito pasar dejándotelo a la casa"
	const generated = "Hi Anton, good afternoon.\n" +
		"Anton, I'm going to be a little late, arriving around 7:00 PM. I'm on my way now, but I have the stereo " +
		"with me and I need to drop it off at your house."
	const want = "Hi Anton, good afternoon. " +
		"Anton, I'm going to be a little late, arriving around 7:00 PM. I'm on my way now, but I have the stereo " +
		"with me and I need to drop it off at your house."

	if got := cleanTranslationOutput(source, generated); got != want {
		t.Fatalf("cleanTranslationOutput() = %q, want %q", got, want)
	}
}

func TestLooksTruncated(t *testing.T) {
	const source = "Hola buenas tardes Antón. Antón voy a llegar un poco más tarde a las 7:00 6:30 7:00 de la noche " +
		"voy de camino pero acá llevo el estéreo y necesito pasar dejándotelo a la casa"
	if !LooksTruncated(source, "Hi Anton, good afternoon.") {
		t.Error("first sentence alone should look truncated")
	}
	if LooksTruncated(source, cleanTranslationOutput(source, "Hi Anton, good afternoon.\nAnton, I'm going to be a little late, "+
		"arriving around 7:00 PM. I'm on my way now, but I have the stereo with me and I need to drop it off at your house.")) {
		t.Error("full translation should not look truncated")
	}
	if LooksTruncated("gracias", "thanks") {
		t.Error("short messages are exempt")
	}
}

func TestCleanTranslationOutput_PreservesMultilineTranslation(t *testing.T) {
	const source = "Good morning.\n\nHow are you?"
	const generated = "Buenos días.\n\n¿Cómo estás?"

	if got := cleanTranslationOutput(source, generated); got != generated {
		t.Fatalf("cleanTranslationOutput() = %q, want %q", got, generated)
	}
}

func TestBuildPrompt_RequiresExactlyOneTranslation(t *testing.T) {
	prompt := buildPrompt("whenever you are available", "en", "es", "es-CR")
	for _, required := range []string{"exactly one best", "without alternatives", "Preserve the source's line and paragraph structure"} {
		if !strings.Contains(prompt, required) {
			t.Errorf("prompt does not contain %q", required)
		}
	}
}
