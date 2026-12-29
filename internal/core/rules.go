package core

import "sort"

// Rule describes one kind of finding. IDs are stable and safe to use in
// configuration files and CI.
type Rule struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Severity Severity `json:"severity"`
	Action   Action   `json:"action"`
	AI       string   `json:"ai,omitempty"` // evidence level it contributes to Origin
	EN       string   `json:"en"`
	ES       string   `json:"es"`
}

// Rules is the full catalogue, keyed by ID.
var Rules = map[string]Rule{}

func rule(id, cat string, sev Severity, act Action, ai, en, es string) {
	Rules[id] = Rule{id, cat, sev, act, ai, en, es}
}

func init() {
	rule("c2pa.manifest", "provenance", High, Remove, "", "C2PA manifest (Content Credentials)", "Manifiesto C2PA (Content Credentials)")
	rule("c2pa.reference", "provenance", Medium, Remove, "", "Link to a remote C2PA manifest", "Enlace a un manifiesto C2PA remoto")
	rule("ai.source-type", "provenance", High, Remove, "declared", "Declares an AI digital source type", "Declara un tipo de origen digital de IA")
	rule("ai.label", "provenance", High, Remove, "declared", "AIGC label (GB 45438 / TC260)", "Etiqueta AIGC (GB 45438 / TC260)")
	rule("ai.generator", "provenance", Medium, Remove, "indicated", "Names an AI tool", "Nombra una herramienta de IA")
	rule("ai.prompt", "privacy", High, Remove, "indicated", "Embedded prompt or generation settings", "Prompt o parámetros de generación incrustados")
	rule("ai.chat-artifact", "text", Medium, Remove, "indicated", "Leftover chatbot citation markup", "Restos de citas de un chatbot")
	rule("ai.tracking", "privacy", Low, Remove, "indicated", "Chatbot tracking parameter in a link", "Parámetro de rastreo de un chatbot en un enlace")

	rule("pixel.declared", "watermark", Medium, Detect, "", "Manifest says the content itself is watermarked", "El manifiesto indica que el contenido lleva marca de agua")
	rule("pixel.watermark", "watermark", Medium, Detect, "indicated", "Known open-source pixel watermark", "Marca de agua de píxeles conocida")
	rule("pixel.stealth-prompt", "privacy", High, Detect, "indicated", "Prompt hidden in pixel low bits", "Prompt oculto en los bits bajos de los píxeles")

	rule("text.payload", "hidden-text", High, Remove, "", "Hidden message in invisible characters", "Mensaje oculto en caracteres invisibles")
	rule("text.tags", "hidden-text", High, Remove, "", "Unicode tag characters", "Caracteres de etiqueta Unicode")
	rule("text.variation", "hidden-text", Medium, Remove, "", "Misplaced variation selectors", "Selectores de variación fuera de lugar")
	rule("text.zero-width", "hidden-text", Medium, Remove, "", "Zero-width characters", "Caracteres de ancho cero")
	rule("text.bidi", "hidden-text", High, Remove, "", "Bidirectional control characters", "Caracteres de control bidireccional")
	rule("text.control", "hidden-text", Medium, Remove, "", "Control or non-characters", "Caracteres de control o no válidos")
	rule("text.space", "hidden-text", Low, Rewrite, "", "Unusual space characters", "Espacios poco habituales")
	rule("text.homoglyph", "hidden-text", Medium, Rewrite, "", "Look-alike letters from another script", "Letras parecidas de otro alfabeto")
	rule("text.private-use", "hidden-text", Info, Keep, "", "Private-use characters", "Caracteres de uso privado")
	rule("text.typography", "text", Info, Keep, "", "Smart quotes, dashes or ellipses", "Comillas tipográficas, rayas o puntos suspensivos")

	rule("privacy.location", "privacy", High, Remove, "", "Location", "Ubicación")
	rule("privacy.device", "privacy", Medium, Remove, "", "Camera or device", "Cámara o dispositivo")
	rule("privacy.serial", "privacy", High, Remove, "", "Serial number or unique device ID", "Número de serie o identificador del dispositivo")
	rule("privacy.author", "privacy", Medium, Remove, "", "Author, owner or account", "Autor, propietario o cuenta")
	rule("privacy.date", "privacy", Low, Remove, "", "Date and time", "Fecha y hora")
	rule("privacy.id", "privacy", Low, Remove, "", "Document or edit-history identifier", "Identificador del documento o de su historial")
	rule("privacy.thumbnail", "privacy", Medium, Remove, "", "Embedded thumbnail", "Miniatura incrustada")
	rule("privacy.revision", "privacy", Medium, Remove, "", "Recoverable earlier revisions", "Versiones anteriores recuperables")

	rule("meta.software", "metadata", Low, Remove, "", "Software name", "Nombre del software")
	rule("meta.comment", "metadata", Low, Remove, "", "Comment or description", "Comentario o descripción")
	rule("meta.tags", "metadata", Low, Remove, "", "Title and descriptive tags", "Título y etiquetas descriptivas")
	rule("meta.exif", "metadata", Low, Remove, "", "EXIF block", "Bloque EXIF")
	rule("meta.xmp", "metadata", Low, Remove, "", "XMP packet", "Paquete XMP")
	rule("meta.iptc", "metadata", Low, Remove, "", "IPTC / Photoshop block", "Bloque IPTC / Photoshop")
	rule("meta.icc", "metadata", Info, Keep, "", "Colour profile", "Perfil de color")
	rule("meta.orientation", "metadata", Info, Keep, "", "Orientation flag", "Indicador de orientación")
	rule("meta.trailer", "metadata", Medium, Remove, "", "Data after the end of the file", "Datos después del final del archivo")
	rule("meta.unknown", "metadata", Low, Remove, "", "Unrecognised metadata block", "Bloque de metadatos no reconocido")
	rule("meta.filename", "metadata", Info, Keep, "", "Revealing file name", "Nombre de archivo revelador")
	rule("meta.encoder", "metadata", Low, Remove, "", "Encoder settings inside the video stream", "Ajustes del codificador dentro del vídeo")
}

// RuleList returns the catalogue sorted by ID.
func RuleList() []Rule {
	out := make([]Rule, 0, len(Rules))
	for _, r := range Rules {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
