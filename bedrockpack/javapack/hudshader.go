package javapack

import (
	"embed"
	"strconv"
	"strings"
)

// The text shader of the HUD overlay (hudoverlay.go). Java's text vertex shader, as each version
// has it (hudshaders/, Java 26.2, 26.3 and 26.4: their uniforms and defines differ), with one
// step before the vertex is projected: a GUI glyph far below the screen is an overlay element's,
// k*hudRegion pixels under the action bar's line for element k, and is moved to the element's
// place. The base pack has the oldest version's shader, an overlay directory per later version
// its own. The pack for older clients (Input.OldClients, 1.21.4 to 26.1) replaces
// rendertype_text.vsh, which those versions name the shader, in four forms: 1.21.4 (uniforms),
// 1.21.6 (uniform blocks), 1.21.9 (GLSL 330) and 26.1 (another lightmap); its overlay entries
// also carry "formats", the key clients before 1.21.9 read.

//go:embed hudshaders/*.vsh
var hudShaderFiles embed.FS

// hudShaderOverlays are the pack overlays with a shader of their own, by directory.
type hudShaderOverlay struct {
	dir, file string
	min, max  int
}

var hudShaderOverlays = []hudShaderOverlay{
	{"", "text_26_2.vsh", minFormat, 96},
	{"delta_hud_26_3", "text_26_3.vsh", 97, 103},
	{"delta_hud_26_4", "text_26_4.vsh", 104, maxFormat},
}

// hudOldShaderOverlays are the same for the pack for older clients (formats 46 to 88).
var hudOldShaderOverlays = []hudShaderOverlay{
	{"", "rendertype_text_1_21_4.vsh", oldFormat, 55},
	{"delta_hud_1_21_6", "rendertype_text_1_21_6.vsh", 56, 68},
	{"delta_hud_1_21_9", "rendertype_text_1_21_9.vsh", 69, 83},
	{"delta_hud_26_1", "rendertype_text_26_1.vsh", 84, 87},
	{"delta_hud_26_2", "text_26_2.vsh", minFormat, minFormat},
}

// hudActionBarY is the action bar's line in GUI pixels from the screen's bottom: Java draws the
// overlay message at height - 68, its text 4 higher.
const hudActionBarY = 72

func hudShaderFunc(lays []hudLayout) string {
	var b strings.Builder
	b.WriteString(`
// Delta HUD overlay: glyphs of element k are k*` + strconv.Itoa(hudRegion) + ` pixels under the action bar's line.
void deltaHud(inout vec3 pos, inout float alpha) {
    if (ProjMat[3].x != -1.0) {
        return;
    }
    vec2 ui = ceil(2.0 / vec2(ProjMat[0][0], -ProjMat[1][1]));
    float ry = pos.y - (ui.y - ` + glslFloat(hudActionBarY) + `);
    if (ry < ` + glslFloat(hudRegion/2) + `) {
        return;
    }
    int k = int(floor(ry / ` + glslFloat(hudRegion) + ` + 0.5));
    vec2 local = vec2(pos.x - ui.x * 0.5, ry - float(k) * ` + glslFloat(hudRegion) + `);
    vec2 at = vec2(0.0);
    vec2 s = vec2(1.0);
    switch (k) {
`)
	for i, l := range lays {
		b.WriteString("    case " + strconv.Itoa(i+1) + ":\n")
		b.WriteString("        at = vec2(" + l.x.glsl("ui.x") + ", " + l.y.glsl("ui.y") + ");\n")
		b.WriteString("        s = vec2(" + l.sx + ", " + l.sy + ");\n")
		if l.alpha < 1 {
			b.WriteString("        alpha = " + glslFloat(l.alpha) + ";\n")
		}
		b.WriteString("        break;\n")
	}
	b.WriteString(`    default:
        alpha = 0.0;
        return;
    }
    pos.xy = at + local * s;
}

`)
	return b.String()
}

// hudShaders writes the text shaders that place the overlay's elements, lays[k] element k's.
func (b *builder) hudShaders(lays []hudLayout) {
	fn := hudShaderFunc(lays)
	list := hudShaderOverlays
	if b.in.OldClients {
		list = hudOldShaderOverlays
	}
	for _, o := range list {
		src, err := hudShaderFiles.ReadFile("hudshaders/" + o.file)
		if err != nil {
			continue
		}
		s := strings.ReplaceAll(string(src), "\r\n", "\n")
		s = strings.Replace(s, "void main() {", fn+"void main() {", 1)
		s = strings.Replace(s, "gl_Position = ProjMat * ModelViewMat * vec4(Position, 1.0);",
			"vec3 deltaPos = Position;\n    float deltaAlpha = 1.0;\n    deltaHud(deltaPos, deltaAlpha);\n    gl_Position = ProjMat * ModelViewMat * vec4(deltaPos, 1.0);", 1)
		s = strings.Replace(s, "    texCoord0 = UV0;", "    vertexColor.a *= deltaAlpha;\n    texCoord0 = UV0;", 1)
		name := "assets/minecraft/shaders/core/text.vsh"
		if strings.HasPrefix(o.file, "rendertype_text") {
			name = "assets/minecraft/shaders/core/rendertype_text.vsh"
		}
		if o.dir != "" {
			name = o.dir + "/" + name
			e := map[string]any{"directory": o.dir, "min_format": o.min, "max_format": o.max}
			if b.in.OldClients {
				e["formats"] = []int{o.min, o.max}
			}
			b.hudOverlayDirs = append(b.hudOverlayDirs, e)
		}
		b.files[name] = []byte(s)
	}
}
