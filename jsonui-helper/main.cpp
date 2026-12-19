// delta-jsonui: lays out Bedrock JSON UI screens for Delta with Perlin's jsonui
// (https://github.com/theperlinproject/jsonui, MIT). Delta runs it as a subprocess and talks
// newline-delimited JSON over stdin/stdout, one response line per request line:
//
//   {"op":"load","packs":[dirs, highest priority first],"assets":[extra texture/font dirs]}
//   {"op":"layout","ref":"server_form.third_party_server_screen","w":640,"h":360,"scale":1,
//    "globals":{"#title_text":...},"factories":{"name":[{"id":..,"collection":..,"index":..,"properties":{..}}]},
//    "collections":{"name":[{"#binding":value,...}]}}
//
// A layout answers with the laid-out control tree in paint order: per control its parent index,
// id, instance path, type, collection and index, layer, rect and clip (GUI units), alpha, enabled,
// text and wrapped lines, resolved properties (texture, uv, uv_size, colour, ...) and property bag,
// and the draw order (indices of the images, labels and custom renderers drawn).
#include <jsonui/jsonui.hpp>

#include <chrono>
#include <cmath>
#include <cstdio>
#include <fstream>
#include <iostream>
#include <memory>
#include <string>
#ifdef _WIN32
#include <fcntl.h>
#include <io.h>
#endif

namespace {
using jsonui::value;

void esc(std::string& o, const std::string& s) {
    o += '"';
    for (unsigned char c : s) {
        if (c == '"' || c == '\\') {
            o += '\\';
            o += static_cast<char>(c);
        } else if (c < 32) {
            char b[8];
            std::snprintf(b, sizeof b, "\\u%04x", c);
            o += b;
        } else
            o += static_cast<char>(c);
    }
    o += '"';
}
void num(std::string& o, double v) {
    char b[32];
    std::snprintf(b, sizeof b, "%.6g", std::isfinite(v) ? v : 0.0);
    o += b;
}
std::string error(const std::string& e) {
    std::string o = "{\"ok\":false,\"error\":";
    esc(o, e);
    return o + "}";
}
const value* get(const value& o, const char* k) {
    return o.Find(k);
}
std::vector<std::filesystem::path> paths(const value* a) {
    std::vector<std::filesystem::path> out;
    if (a)
        for (const auto& p : a->ArrayOrEmpty())
            out.push_back(std::filesystem::u8path(p.StringOrEmpty()));
    return out;
}

struct helper {
    std::unique_ptr<jsonui::context> ctx;

    std::string load(const value& req) {
        auto packs = paths(get(req, "packs"));
        auto assets = paths(get(req, "assets"));
        ctx = std::make_unique<jsonui::context>();
        ctx->set_platform(jsonui::platform::windows_desktop);
        ctx->set_locale(get(req, "locale") ? get(req, "locale")->StringOrEmpty() : "en_US");
        const bool ok = ctx->load_packs(packs);
        auto roots = assets;
        roots.insert(roots.end(), packs.begin(), packs.end());
        ctx->set_asset_roots(roots);
        std::string o = ok ? "{\"ok\":true" : "{\"ok\":false,\"error\":\"load_packs failed\"";
        o += ",\"fonts\":";
        esc(o, ctx->fonts() ? ctx->fonts()->description() : "");
        o += ",\"diagnostics\":[";
        int n = 0;
        for (const auto& d : ctx->diagnostics()) {
            if (n >= 50)
                break;
            o += n++ ? "," : "";
            esc(o, d);
        }
        return o + "]}";
    }

    std::string layout(const value& req) {
        if (!ctx)
            return error("no packs loaded");
        const auto t0 = std::chrono::steady_clock::now();
        const std::string ref = get(req, "ref") ? get(req, "ref")->StringOrEmpty() : "server_form.third_party_server_screen";
        const float w = static_cast<float>(get(req, "w") ? get(req, "w")->NumberOr(640) : 640);
        const float h = static_cast<float>(get(req, "h") ? get(req, "h")->NumberOr(360) : 360);
        const float scale = static_cast<float>(get(req, "scale") ? get(req, "scale")->NumberOr(1) : 1);
        auto screen = ctx->create(ref);
        screen.set_gui_scale(scale);
        if (auto* g = get(req, "globals"))
            for (const auto& [k, v] : g->ObjectOrEmpty()) {
                if (k.starts_with('$'))
                    screen.set_variable(k, v);
                else
                    screen.set(k, v);
            }
        if (auto* c = get(req, "collections"))
            for (const auto& [name, rows] : c->ObjectOrEmpty()) {
                std::vector<jsonui::bindings> out;
                for (const auto& r : rows.ArrayOrEmpty()) {
                    jsonui::bindings b;
                    for (const auto& [k, v] : r.ObjectOrEmpty())
                        b.insert_or_assign(k, v);
                    out.push_back(std::move(b));
                }
                screen.set_collection(name, std::move(out));
            }
        if (auto* f = get(req, "factories"))
            for (const auto& [name, items] : f->ObjectOrEmpty()) {
                std::vector<jsonui::factory_item> out;
                for (const auto& it : items.ArrayOrEmpty()) {
                    jsonui::factory_item fi;
                    fi.id = get(it, "id") ? get(it, "id")->StringOrEmpty() : "";
                    if (auto* c = get(it, "collection"))
                        fi.collection = c->StringOrEmpty();
                    if (auto* i = get(it, "index"))
                        fi.index = static_cast<int>(i->NumberOr(-1));
                    if (auto* p = get(it, "properties"))
                        for (const auto& [k, v] : p->ObjectOrEmpty())
                            fi.properties.insert_or_assign(k, v);
                    out.push_back(std::move(fi));
                }
                screen.set_factory(name, std::move(out));
            }
        screen.fire("screen.entrance");
        // Entrance animations (the screen's slide and fade) run to their end: the settled screen.
        const double settle = get(req, "time") ? get(req, "time")->NumberOr(1) : 1;
        screen.layout({w, h});
        for (double t = 0; t < settle; t += 0.25) {
            screen.update(0.25);
            screen.layout({w, h});
        }
        const auto& fr = screen.layout({w, h});
        const auto ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count();
        std::string o;
        o.reserve(fr.controls.size() * 400);
        o += "{\"ok\":true,\"ms\":";
        num(o, ms);
        o += ",\"controls\":[";
        for (std::size_t i = 0; i < fr.controls.size(); ++i) {
            const auto& c = fr.controls[i];
            o += i ? ",{" : "{";
            o += "\"p\":";
            o += c.parent_index == jsonui::no_control ? "-1" : std::to_string(c.parent_index);
            o += ",\"id\":";
            esc(o, c.id);
            o += ",\"path\":";
            esc(o, c.path);
            o += ",\"type\":";
            esc(o, c.type);
            if (!c.collection.empty()) {
                o += ",\"coll\":";
                esc(o, c.collection);
            }
            o += ",\"index\":" + std::to_string(c.index) + ",\"layer\":" + std::to_string(c.layer) + ",\"rect\":[";
            num(o, c.bounds.x), o += ",", num(o, c.bounds.y), o += ",", num(o, c.bounds.width), o += ",", num(o, c.bounds.height);
            o += "],\"clip\":[";
            num(o, c.clip.x), o += ",", num(o, c.clip.y), o += ",", num(o, c.clip.width), o += ",", num(o, c.clip.height);
            o += "],\"alpha\":";
            num(o, c.alpha);
            o += c.enabled ? ",\"enabled\":true" : ",\"enabled\":false";
            if (!c.text.empty()) {
                o += ",\"text\":";
                esc(o, c.text);
            }
            if (!c.lines.empty()) {
                o += ",\"lines\":[";
                for (std::size_t k = 0; k < c.lines.size(); ++k) {
                    o += k ? "," : "";
                    esc(o, c.lines[k]);
                }
                o += "]";
            }
            if (c.scroll_range > 0) {
                o += ",\"scroll\":[";
                num(o, c.scroll_offset), o += ",", num(o, c.scroll_range);
                o += "]";
            }
            if (c.properties.IsObject())
                o += ",\"props\":" + c.properties.Dump();
            if (c.property_bag.IsObject() && !c.property_bag.ObjectOrEmpty().empty())
                o += ",\"bag\":" + c.property_bag.Dump();
            o += "}";
        }
        o += "],\"draws\":[";
        for (std::size_t i = 0; i < fr.draws.size(); ++i) {
            o += i ? "," : "";
            o += std::to_string(fr.draws[i].control_index);
        }
        o += "],\"missing\":[";
        int n = 0;
        for (const auto& m : screen.report().missingControls) {
            if (n >= 50)
                break;
            o += n++ ? "," : "";
            esc(o, m);
        }
        return o + "]}";
    }
};
}

int main(int argc, char** argv) {
#ifdef _WIN32
    _setmode(_fileno(stdin), _O_BINARY);
    _setmode(_fileno(stdout), _O_BINARY);
#endif
    if (argc > 1 && std::string_view(argv[1]) == "--version") {
        std::cout << "delta-jsonui 1 (Perlin jsonui " PERLIN_JSONUI_COMMIT_STR ")\n";
        return 0;
    }
    if (argc == 4 && std::string_view(argv[1]) == "--extract-fonts") {
        // The game's fonts out of its vanilla pack (loose or in __brarchive/font.brarchive) into
        // OUT/font: the pack Delta gives the helper for Bedrock's own text metrics.
        jsonui::assets src({std::filesystem::u8path(argv[2])});
        const auto out = std::filesystem::u8path(argv[3]) / "font";
        std::filesystem::create_directories(out);
        std::vector<std::string> names{"default8.png", "default8.json", "default8_1.png", "default8_2.png", "ascii_sga.png",
                                       "ascii_sga.json", "emoticons.json", "font_metadata.json", "glyph_E0.png",
                                       "minecraft-ten.ttf", "Mojangles.ttf"};
        for (int i = 0; i < 256; ++i) {
            char b[16];
            std::snprintf(b, sizeof b, "glyph_%02X.png", i);
            names.emplace_back(b);
        }
        int n = 0;
        for (const auto& name : names)
            if (auto data = src.read("font/" + name)) {
                std::ofstream f(out / name, std::ios::binary);
                f.write(data->data(), static_cast<std::streamsize>(data->size()));
                ++n;
            }
        std::cout << n << " font files\n";
        return n ? 0 : 1;
    }
    std::ios::sync_with_stdio(false);
    helper h;
    for (std::string line; std::getline(std::cin, line);) {
        if (line.empty())
            continue;
        std::string out;
        try {
            value req;
            std::string err;
            if (!value::Parse(line, req, err))
                out = error("bad request: " + err);
            else {
                const std::string op = get(req, "op") ? get(req, "op")->StringOrEmpty() : "";
                if (op == "load")
                    out = h.load(req);
                else if (op == "layout")
                    out = h.layout(req);
                else if (op == "quit")
                    return 0;
                else
                    out = error("unknown op " + op);
            }
        } catch (const std::exception& e) {
            out = error(e.what());
        }
        std::cout << out << '\n' << std::flush;
    }
    return 0;
}
