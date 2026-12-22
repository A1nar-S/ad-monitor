package deals

import (
	"strings"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
)

// Emojis of an alert, to take it in at a glance. The gem finder's page draws
// its own icons, so its texts (FieldsIn, LinesIn) have none.
var (
	toneEmojis = map[Tone]string{
		ToneGreat: "🔥", ToneGood: "👍", ToneNeutral: "😐", ToneMixed: "❓", ToneBad: "👎", ToneAwful: "💩", ToneWarn: "🚩",
	}
	buyEmojis = [...]string{"❌", "😐", "✅", "🚩"} // by Buy
	// overallEmoji and lineEmojis (by Line.Key) go before the fields' names.
	overallEmoji = "⭐"
	lineEmojis   = map[string]string{
		"price": "🏷️", "mileage": "📏", "inspection": "📋", "engine": "⚙️", "gearbox": "🕹️", "reliability": "📊", "equipment": "🧰",
		"on_sale": "⏳",
	}
)

const (
	hasEmoji      = "✅"
	lacksEmoji    = "❌"
	untickedEmoji = "⚠️"
)

// AlertFieldsIn are FieldsIn for a chat message: an emoji before every name
// and verdict, and the versions and equipment on lines of their own.
func AlertFieldsIn(r Ratings, l Lang) []events.Field {
	fields := FieldsIn(r, l)
	i := 0
	if b, _, ok := r.OverallIn(l); ok {
		fields[i].Name = overallEmoji + " " + fields[i].Name
		fields[i].Value = buyEmojis[b] + " " + fields[i].Value
		i++
	}
	for _, ln := range LinesIn(r, l) { // the rest of the fields, in order
		f := &fields[i]
		f.Name = lineEmojis[ln.Key] + " " + f.Name
		switch ln.Key {
		case "engine":
			f.Value = r.Engine.alert(l, partEngine)
		case "gearbox":
			f.Value = r.Gearbox.alert(l, partGearbox)
		case "equipment":
			f.Value = r.Equipment.alert(l)
		}
		f.Value = toneEmojis[ln.Tone] + " " + f.Value
		i++
	}
	return fields
}

// alert is text with each version on its own line.
func (n Note) alert(l Lang, p part) string {
	lines := []string{n.head(l, p)}
	for _, v := range n.Versions {
		lines = append(lines, toneEmojis[ratingTones[v.Rating]]+" "+v.nameIn(l)+": "+v.notesIn(l))
	}
	return strings.Join(lines, "\n")
}

// alert is TextIn with each sentence on its own line.
func (r EquipmentRating) alert(l Lang) string {
	verdict, has, lacks, unticked := r.sentences(l)
	lines := []string{verdict}
	for _, s := range []struct{ emoji, text string }{{hasEmoji, has}, {lacksEmoji, lacks}, {untickedEmoji, unticked}} {
		if s.text != "" {
			lines = append(lines, s.emoji+" "+s.text)
		}
	}
	return strings.Join(lines, "\n")
}
