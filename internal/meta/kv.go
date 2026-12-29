package meta

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/savagine/marklessx/internal/c2pa"
	"github.com/savagine/marklessx/internal/core"
)

func norm(k string) string {
	k = strings.ToLower(k)
	if i := strings.LastIndexAny(k, ":/"); i >= 0 && i < len(k)-1 {
		k = k[i+1:]
	}
	return strings.NewReplacer(" ", "", "_", "", "-", "", ".", "", "©", "", "\u00a9", "").Replace(k)
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	promptKeys   = set("parameters prompt workflow negativeprompt sdmetadata invokeaimetadata invokeaigraph invokeaiworkflow dream generationdata suiimageparams fooocusscheme extraprompt aipromptinformation aipromptwritername generationparameters promptmetadata cprompt")
	softwareKeys = set("software creatortool encoder encodedby producer generator tool too swr processingsoftware writingapp muxingapp encodingtool application originatingprogram claimgenerator softwareagent hostcomputersoftware isft tsse tenc aisystemused aisystemversionused engine model_name modelname historysoftwareagent creatorsoftware appversion source credit handlername comapplequicktimesoftware")
	authorKeys   = set("artist author creator byline bylinetitle owner ownername cameraownername copyright rights copyrightnotice cprt aut art publisher company manager lastmodifiedby initialcreator contact webstatement usageterms iart icop tpe1 tcop tcom tpub composer performer albumartist writereditor username account accountid userid xpauthor captionwriter aipromptwritername comapplequicktimeauthor")
	locationKeys = set("gps location xyz loci city country countryname countryprimarylocationname countrycode state provincestate sublocation gpslatitude gpslongitude gpsposition gpscoordinates iarl comapplequicktimelocationiso6709 locationcreated locationshown")
	dateKeys     = set("date day datetime datetimeoriginal datetimedigitized creationdate createdate modifydate metadatadate moddate creationtime datecreated timecreated digitalcreationdate digitalcreationtime icrd tdrc tyer year daterecorded dateutc idit dateencoded datetagged releasedate comapplequicktimecreationdate created modified lastprinted originationdate originationtime")
	serialKeys   = set("bodyserialnumber lensserialnumber serialnumber cameraserialnumber internalserialnumber imageuniqueid contentidentifier comapplequicktimecontentidentifier androidversion comandroidversion")
	deviceKeys   = set("make model lensmodel lensmake hostcomputer cameramodelname uniquecameramodel mak mod comapplequicktimemake comapplequicktimemodel comandroidmanufacturer comandroidmodel")
	idKeys       = set("documentid instanceid originaldocumentid derivedfrom uniqueidentifier umid segmentuid versionid revision editingcycles editingduration totaltime template pieceinfo rsid")
	titleKeys    = set("title nam tit2 tit1 tit3 inam album alb talb iprd genre gen tcon ignr track trkn trck disk tpos keywords ikey subject isbj covr cover coverart apic picture metadatablockpicture headline objectname language tlan tempo tbpm grouping compilation tracknumber discnumber")
	sdRe         = regexp.MustCompile(`(?s)Steps: \d+.*(Sampler|CFG scale|Seed): `)
	mjRe         = regexp.MustCompile(`Job ID: ?[0-9a-f-]{36}|--(ar|v|stylize|chaos|niji) [\d:.]+`)
	grokRe       = regexp.MustCompile(`^Signature: ?[A-Za-z0-9+/=]{40,}`)
	coordRe      = regexp.MustCompile(`^[+-]\d{2,3}\.\d+[+-]\d{2,3}\.\d+`)
)

// Class explains one key/value pair.
type Class struct {
	Rule string
	Tool string
}

// Classify decides which rule a field falls under.
func Classify(key, value string) Class {
	k := norm(key)
	software := softwareKeys[k]
	if k == "digitalsourcetype" {
		if ai, _ := c2pa.IsAISource(value); ai {
			return Class{Rule: "ai.source-type"}
		}
	}
	if l, ok := AIGC(value); ok {
		return Class{Rule: "ai.label", Tool: Tool(l, true)}
	}
	t := Tool(value, software)
	switch {
	case promptKeys[k] && value != "", sdRe.MatchString(value):
		if t == "" {
			t = promptTool(key, value)
		}
		return Class{"ai.prompt", t}
	case mjRe.MatchString(value) && strings.Contains(value, "Job ID"):
		return Class{"ai.prompt", "Midjourney"}
	case strings.HasPrefix(value, "{") && strings.Contains(value, `"sampler"`) && (strings.Contains(value, `"prompt"`) || strings.Contains(value, `"uc"`)):
		return Class{"ai.prompt", t}
	case grokRe.MatchString(value):
		return Class{"ai.generator", "xAI Grok"}
	case t != "":
		return Class{"ai.generator", t}
	case serialKeys[k]:
		return Class{Rule: "privacy.serial"}
	case locationKeys[k] || strings.HasPrefix(k, "gps") || coordRe.MatchString(value):
		return Class{Rule: "privacy.location"}
	case deviceKeys[k]:
		return Class{Rule: "privacy.device"}
	case dateKeys[k]:
		return Class{Rule: "privacy.date"}
	case software:
		return Class{Rule: "meta.software"}
	case authorKeys[k]:
		return Class{Rule: "privacy.author"}
	case idKeys[k]:
		return Class{Rule: "privacy.id"}
	case titleKeys[k]:
		return Class{Rule: "meta.tags"}
	}
	return Class{Rule: "meta.comment"}
}

func promptTool(key, value string) string {
	switch {
	case strings.Contains(value, "class_type"), strings.Contains(value, "last_node_id"):
		return "ComfyUI"
	case strings.HasPrefix(strings.ToLower(key), "invokeai"):
		return "InvokeAI"
	case strings.Contains(value, "sui_image_params"):
		return "SwarmUI"
	case sdRe.MatchString(value):
		return "Stable Diffusion"
	}
	return ""
}

// KV classifies and reports one metadata field.
func KV(c *core.Ctx, where, key, value string) {
	cl := Classify(key, value)
	c.Add(core.Finding{Rule: cl.Rule, Tool: cl.Tool, Where: where, Detail: label(key, value)})
}

// KVNotable reports the field only if it says something specific, for use where
// the surrounding block already has a finding of its own.
func KVNotable(c *core.Ctx, where, key, value string) {
	if cl := Classify(key, value); cl.Rule != "meta.comment" && cl.Rule != "meta.tags" && value != "" {
		c.Add(core.Finding{Rule: cl.Rule, Tool: cl.Tool, Where: where, Detail: label(key, value)})
	}
}

func label(key, value string) string {
	if value == "" {
		return key
	}
	return key + ": " + value
}

// AIGC recognises the implicit label that GB 45438 / TC260 requires in China:
// a JSON object with a Label field and producer or propagator identifiers. It
// returns the producer when the label declares AI content.
func AIGC(value string) (producer string, ok bool) {
	i, j := strings.IndexByte(value, '{'), strings.LastIndexByte(value, '}')
	if i < 0 || j <= i || !strings.Contains(value, "Label") {
		return "", false
	}
	return aigc([]byte(value[i:j+1]), 0)
}

func aigc(b []byte, depth int) (string, bool) {
	var m map[string]json.RawMessage
	if depth > 3 || json.Unmarshal(b, &m) != nil {
		return "", false
	}
	text := func(k string) string {
		var s string
		if json.Unmarshal(m[k], &s) != nil {
			s = string(m[k])
		}
		return strings.TrimSpace(s)
	}
	if _, wrapped := m["AIGC"]; wrapped {
		inner := m["AIGC"]
		var s string
		if json.Unmarshal(inner, &s) == nil {
			inner = json.RawMessage(s)
		}
		return aigc(inner, depth+1)
	}
	_, a := m["ContentProducer"]
	_, b2 := m["ProduceID"]
	_, p := m["ContentPropagator"]
	if !(a || b2 || p) {
		return "", false
	}
	// 1: AI-generated, 2: possibly, 3: suspected.
	switch text("Label") {
	case "1", "2", "3":
		return text("ContentProducer"), true
	}
	return "", false
}
