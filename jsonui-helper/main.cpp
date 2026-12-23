// delta-jsonui: lays out Bedrock JSON UI screens for Delta with Perlin's jsonui
// (https://github.com/theperlinproject/jsonui, MIT). Delta runs it as a subprocess and talks
// newline-delimited JSON over stdin/stdout, one response line per request line:
//
//   {"op":"load","packs":[dirs, highest priority first],"assets":[extra texture/font dirs]}
//   {"op":"layout","ref":"server_form.third_party_server_screen","w":640,"h":360,"scale":1,
//    "globals":{"#title_text":...},"factories":{"name":[{"id":..,"collection":..,"index":..,"properties":{..}}]},
//    "collections":{"name":[{"#binding":value,...}]}}
//
// The HUD (Delta's HUD overlay) is a layout of "hud.hud_screen": factory items may carry "vars"
// (factory variables such as $actionbar_text), "time":0 keeps animations at their first frame, and
// "show_all":true lays every control out shown (where a pack's controls are, whatever their
// bindings say now), "defer_hidden":false evaluates hidden subtrees too, "fresh":true starts the
// screen anew (its animations from the start); else a screen is kept per reference and mode.
//
// A layout answers with the laid-out control tree in paint order: per control its parent index,
// id, instance path, type, collection and index, layer, rect and clip (GUI units), alpha, enabled,
// text and wrapped lines, resolved properties (texture, uv, uv_size, colour, ...) and property bag,
// and the draw order (indices of the images, labels and custom renderers drawn).
#include <jsonui/jsonui.hpp>
#include <jsonui/assets.hpp>
#include <jsonui/sprite.hpp>

#include <chrono>
#include <cmath>
#include <cstdio>
#include <fstream>
#include <iostream>
#include <algorithm>
#include <memory>
#include <unordered_map>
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

// The words a pack's ui files compare a form's title with: the quoted strings of expressions
// that read #title_text ("(#title_text - 'cbm:pc')", "('§j§l:' + ...)").
std::vector<std::string> titleWords(const std::vector<std::filesystem::path>& packs) {
    std::vector<std::string> out;
    for (const auto& root : packs) {
        std::error_code ec;
        for (auto it = std::filesystem::recursive_directory_iterator(root / "ui", ec);
             !ec && it != std::filesystem::recursive_directory_iterator(); it.increment(ec)) {
            if (!it->is_regular_file(ec) || it->path().extension() != ".json")
                continue;
            std::ifstream f(it->path(), std::ios::binary);
            std::string text((std::istreambuf_iterator<char>(f)), std::istreambuf_iterator<char>());
            for (std::size_t at = text.find("#title_text"); at != std::string::npos; at = text.find("#title_text", at + 1)) {
                const auto lineStart = text.rfind('"', at), lineEnd = text.find('"', at);
                if (lineStart == std::string::npos || lineEnd == std::string::npos)
                    continue;
                const auto expr = text.substr(lineStart + 1, lineEnd - lineStart - 1);
                for (std::size_t q = expr.find('\''); q != std::string::npos; q = expr.find('\'', q + 1)) {
                    const auto e = expr.find('\'', q + 1);
                    if (e == std::string::npos)
                        break;
                    auto word = expr.substr(q + 1, e - q - 1);
                    q = e;
                    if (word.size() >= 2 && word.size() <= 64 && std::ranges::find(out, word) == out.end())
                        out.push_back(word);
                }
            }
            if (out.size() > 400)
                return out;
        }
    }
    return out;
}

struct helper {
    std::unique_ptr<jsonui::context> ctx;
    std::unordered_map<std::string, std::unique_ptr<jsonui::screen>> screens;
    std::unordered_map<std::string, std::vector<std::string>> globalsSet, collectionsSet;
    std::unordered_map<std::string, std::unordered_map<std::string, int>> radioChoice;

    std::string load(const value& req) {
        auto packs = paths(get(req, "packs"));
        auto assets = paths(get(req, "assets"));
        screens.clear();
        radioChoice.clear();
        globalsSet.clear();
        collectionsSet.clear();
        ctx = std::make_unique<jsonui::context>();
        ctx->set_platform(jsonui::platform::windows_desktop);
        ctx->set_locale(get(req, "locale") ? get(req, "locale")->StringOrEmpty() : "en_US");
        const bool ok = ctx->load_packs(packs);
        auto roots = assets;
        roots.insert(roots.end(), packs.begin(), packs.end());
        ctx->set_asset_roots(roots);
        // Prebuild: the form screen evaluated once with every hidden screen of the packs too
        // (and a form of each factory kind), so their definitions are compiled now and a form
        // later only binds its data.
        double prebuildMs = 0;
        std::size_t prebuilt = 0;
        if (ok && (!get(req, "prebuild") || get(req, "prebuild")->BoolOr(true))) {
            const auto t = std::chrono::steady_clock::now();
            try {
                const std::string ref = "server_form.third_party_server_screen";
                auto& slot = screens[ref];
                slot = std::make_unique<jsonui::screen>(ctx->create(ref));
                for (const char* kind : {"custom_form", "long_form"}) {
                    jsonui::factory_item fi;
                    fi.id = kind;
                    slot->set_factory("server_form_factory", {fi});
                    slot->layout({640, 360});
                }
                jsonui::services svc;
                svc.deferHiddenSubtrees = true;
                slot->set_services(std::move(svc));
                slot->fire("screen.entrance");
                slot->layout({640, 360});
                // Each screen a form title selects (the quoted words the packs' bindings test
                // #title_text against), laid out once with that title.
                jsonui::factory_item fi;
                fi.id = "long_form";
                slot->set_factory("server_form_factory", {fi});
                for (const auto& title : titleWords(packs)) {
                    slot->set("#title_text", jsonui::value(title));
                    slot->layout({640, 360});
                    slot->update(30);
                    slot->layout({640, 360});
                }
                slot->unset("#title_text");
                prebuilt = titleWords(packs).size();
            } catch (const std::exception&) {
                screens.clear();
            }
            prebuildMs = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t).count();
        }
        std::string o = ok ? "{\"ok\":true" : "{\"ok\":false,\"error\":\"load_packs failed\"";
        o += ",\"prebuilt\":" + std::to_string(prebuilt) + ",\"prebuild_ms\":";
        num(o, prebuildMs);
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
        // One screen per reference is kept across requests: a new form only rebinds its data
        // (globals, factories, collections) and the engine reuses what did not change.
        const bool showAll = get(req, "show_all") && get(req, "show_all")->BoolOr(false);
        const bool deferHidden = !get(req, "defer_hidden") || get(req, "defer_hidden")->BoolOr(true);
        const std::string key = showAll ? ref + "\x01all" : deferHidden ? ref : ref + "\x01eval";
        auto& slot = screens[key];
        if (get(req, "fresh") && get(req, "fresh")->BoolOr(false)) {
            // A new screen: its animations start again from this request (a HUD frame).
            slot.reset();
            globalsSet.erase(key);
            collectionsSet.erase(key);
        }
        const bool fresh = !slot;
        if (fresh) {
            slot = std::make_unique<jsonui::screen>(ctx->create(ref));
            slot->set_gui_scale(scale);
            jsonui::services svc;
            if (showAll) {
                // Every control laid out shown (its #visible overridden after its bindings ran).
                static const jsonui::bindings shown{{"#visible", value(true)}};
                svc.controlOverrides = [](std::string_view) { return &shown; };
            } else {
                // A pack's form screens hang in one tree, chosen by the title: the hidden ones
                // are not evaluated until a form shows them ("defer_hidden":false: all are).
                svc.deferHiddenSubtrees = deferHidden;
            }
            slot->set_services(std::move(svc));
        }
        auto& screen = *slot;
        auto& last = globalsSet[key];
        std::vector<std::string> now;
        if (auto* g = get(req, "globals"))
            for (const auto& [k, v] : g->ObjectOrEmpty()) {
                now.push_back(k);
                if (k.starts_with('$'))
                    screen.set_variable(k, v);
                else
                    screen.set(k, v);
            }
        for (const auto& k : last)
            if (std::find(now.begin(), now.end(), k) == now.end())
                k.starts_with('$') ? (void)screen.unset_variable(k) : (void)screen.unset(k);
        last = now;
        auto& lastColl = collectionsSet[key];
        std::vector<std::string> nowColl;
        if (auto* c = get(req, "collections"))
            for (const auto& [name, rows] : c->ObjectOrEmpty()) {
                nowColl.push_back(name);
                std::vector<jsonui::bindings> out;
                for (const auto& r : rows.ArrayOrEmpty()) {
                    jsonui::bindings b;
                    for (const auto& [k, v] : r.ObjectOrEmpty())
                        b.insert_or_assign(k, v);
                    out.push_back(std::move(b));
                }
                screen.set_collection(name, std::move(out));
            }
        for (const auto& k : lastColl)
            if (std::find(nowColl.begin(), nowColl.end(), k) == nowColl.end())
                screen.set_collection(k, {});
        lastColl = nowColl;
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
                    if (auto* p = get(it, "vars"))
                        for (const auto& [k, v] : p->ObjectOrEmpty())
                            fi.vars.insert_or_assign(k, v);
                    out.push_back(std::move(fi));
                }
                screen.set_factory(name, std::move(out));
            }
        const auto tBind = std::chrono::steady_clock::now();
        if (fresh)
            screen.fire("screen.entrance");
        // Animations run to their end: the settled screen (one long step after the layout that
        // starts them, then the layout that shows where they ended).
        const double settle = get(req, "time") ? get(req, "time")->NumberOr(30) : 30;
        screen.layout({w, h});
        const auto tLayout = std::chrono::steady_clock::now();
        if (settle > 0 && screen.animating()) {
            screen.update(settle);
            screen.layout({w, h});
        }
        // Radio groups (a dropdown's options): the host's choice per collection, by the
        // group name the laid-out toggles of that collection carry.
        if (auto* radio = get(req, "radio"); radio && !radio->ObjectOrEmpty().empty()) {
            const auto& first = screen.layout({w, h});
            std::unordered_map<std::string, int> chosen;
            for (const auto& c : first.controls)
                if (c.type == "toggle")
                    if (auto* want = radio->Find(c.collection))
                        if (auto* name = c.properties.Find("toggle_name"); name && name->IsString())
                            chosen[name->StringOrEmpty()] = static_cast<int>(want->NumberOr(0));
            if (chosen != radioChoice[key] && !showAll) {
                radioChoice[key] = std::move(chosen);
                jsonui::services svc;
                svc.deferHiddenSubtrees = true;
                svc.radioSelection = &radioChoice[key];
                screen.set_services(std::move(svc));
            }
        }
        const auto& fr = screen.layout({w, h});
        const auto ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - t0).count();
        std::string o;
        o.reserve(fr.controls.size() * 400);
        o += "{\"ok\":true,\"ms\":";
        num(o, ms);
        const auto d = [](auto a, auto b) { return std::chrono::duration<double, std::milli>(b - a).count(); };
        o += ",\"bind_ms\":";
        num(o, d(t0, tBind));
        o += ",\"layout_ms\":";
        num(o, d(tBind, tLayout));
        o += ",\"compiled\":" + std::to_string(screen.compilation_count()) + ",\"evals\":" + std::to_string(screen.evaluation_count());
        o += ",\"reused\":" + std::to_string(screen.last_evaluation().reused) + ",\"rebuilt\":" + std::to_string(screen.last_evaluation().rebuilt);
        // Controls inside a scroll view: the host scrolls and cuts those itself.
        std::vector<char> scrolled(fr.controls.size());
        const auto pics = ctx->resources();
        o += ",\"controls\":[";
        for (std::size_t i = 0; i < fr.controls.size(); ++i) {
            const auto& c = fr.controls[i];
            if (c.parent_index != jsonui::no_control && std::size_t(c.parent_index) < i)
                scrolled[i] = scrolled[c.parent_index] || fr.controls[c.parent_index].type == "scroll_view";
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
            o += "]";
            if (scrolled[i])
                o += ",\"scrolled\":true";
            // A picture as it is drawn: where (GUI units) and which part of the texture (texels),
            // [x, y, w, h, u, v, uw, vh, texture w, h]; [] when nothing of it shows. Not given for
            // one drawn in several parts (nine-slice, tiled).
            if (const auto* t = c.type == "image" ? c.properties.Find("texture") : nullptr; t && t->IsString() && pics) {
                if (const auto tex = pics->texture(t->StringOrEmpty(), jsonui::texture_file_system(c.properties))) {
                    auto node = c;
                    if (scrolled[i])
                        node.clip = {-1e6f, -1e6f, 2e6f, 2e6f};
                    const auto quads = jsonui::sprite_geometry(node, *tex);
                    if (quads.size() < 2) {
                        o += ",\"quad\":[";
                        if (!quads.empty()) {
                            const auto& q = quads[0];
                            const float v[] = {q.destination.x, q.destination.y, q.destination.width, q.destination.height,
                                               q.source.x, q.source.y, q.source.width, q.source.height,
                                               float(tex->width), float(tex->height)};
                            for (int k = 0; k < 10; ++k) {
                                o += k ? "," : "";
                                num(o, v[k]);
                            }
                        }
                        o += "]";
                    }
                }
            }
            o += ",\"alpha\":";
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
