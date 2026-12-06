// A small JSON reader for what dms prints (dms config get, dms service
// devices): values, objects in their order, strings with escapes.
#pragma once
#include <cctype>
#include <cstdlib>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

struct Json {
  enum Type { Null, Bool, Number, String, Array, Object } type = Null;
  bool b = false;
  double n = 0;
  std::string s; // UTF-8
  std::vector<Json> items;
  std::vector<std::pair<std::string, Json>> members;

  // The member's value; a null one when there is none or this isn't an object.
  // The member of the name, as dms reads names: any case (the same case
  // first).
  const Json &operator[](const std::string &name) const {
    static const Json none;
    for (auto &m : members)
      if (m.first == name) return m.second;
    for (auto &m : members)
      if (sameName(m.first, name)) return m.second;
    return none;
  }
  static bool sameName(const std::string &a, const std::string &b) {
    if (a.size() != b.size()) return false;
    for (size_t i = 0; i < a.size(); i++)
      if (std::tolower((unsigned char)a[i]) != std::tolower((unsigned char)b[i])) return false;
    return true;
  }
  std::string str() const { return type == String ? s : std::string(); }

  // Parses the text; false when it isn't JSON.
  static bool parse(const std::string &text, Json &out) {
    size_t i = 0;
    if (!value(text, i, out, 0)) return false;
    space(text, i);
    return i == text.size();
  }

private:
  static void space(const std::string &t, size_t &i) {
    while (i < t.size() && (t[i] == ' ' || t[i] == '\t' || t[i] == '\n' || t[i] == '\r')) i++;
  }
  static bool literal(const std::string &t, size_t &i, const char *word) {
    size_t n = std::char_traits<char>::length(word);
    if (t.compare(i, n, word) != 0) return false;
    i += n;
    return true;
  }
  static void utf8(std::string &out, unsigned long c) {
    if (c < 0x80) out += char(c);
    else if (c < 0x800) out += char(0xC0 | c >> 6), out += char(0x80 | (c & 0x3F));
    else if (c < 0x10000)
      out += char(0xE0 | c >> 12), out += char(0x80 | (c >> 6 & 0x3F)), out += char(0x80 | (c & 0x3F));
    else
      out += char(0xF0 | c >> 18), out += char(0x80 | (c >> 12 & 0x3F)), out += char(0x80 | (c >> 6 & 0x3F)),
          out += char(0x80 | (c & 0x3F));
  }
  static bool hex4(const std::string &t, size_t &i, unsigned long &c) {
    if (i + 4 > t.size()) return false;
    c = std::stoul(t.substr(i, 4), nullptr, 16);
    i += 4;
    return true;
  }
  static bool string(const std::string &t, size_t &i, std::string &out) {
    if (t[i] != '"') return false;
    for (i++; i < t.size();) {
      char c = t[i++];
      if (c == '"') return true;
      if (c != '\\') {
        out += c;
        continue;
      }
      if (i >= t.size()) return false;
      switch (char e = t[i++]) {
      case 'n': out += '\n'; break;
      case 't': out += '\t'; break;
      case 'r': out += '\r'; break;
      case 'b': out += '\b'; break;
      case 'f': out += '\f'; break;
      case 'u': {
        unsigned long c1;
        if (!hex4(t, i, c1)) return false;
        if (c1 >= 0xD800 && c1 < 0xDC00 && t.compare(i, 2, "\\u") == 0) {
          size_t j = i + 2;
          unsigned long c2;
          if (hex4(t, j, c2) && c2 >= 0xDC00 && c2 < 0xE000) {
            c1 = 0x10000 + ((c1 - 0xD800) << 10) + (c2 - 0xDC00);
            i = j;
          }
        }
        utf8(out, c1);
        break;
      }
      default: out += e; // " \ /
      }
    }
    return false;
  }
  static bool value(const std::string &t, size_t &i, Json &out, int depth) {
    space(t, i);
    if (i >= t.size() || depth > 64) return false;
    char c = t[i];
    if (c == '"') {
      out.type = String;
      return string(t, i, out.s);
    }
    if (c == '{' || c == '[') {
      bool obj = c == '{';
      out.type = obj ? Object : Array;
      i++;
      space(t, i);
      if (i < t.size() && t[i] == (obj ? '}' : ']')) return ++i, true;
      for (;;) {
        Json v;
        std::string name;
        if (obj) {
          space(t, i);
          if (i >= t.size() || !string(t, i, name)) return false;
          space(t, i);
          if (i >= t.size() || t[i++] != ':') return false;
        }
        if (!value(t, i, v, depth + 1)) return false;
        if (obj) out.members.emplace_back(std::move(name), std::move(v));
        else out.items.push_back(std::move(v));
        space(t, i);
        if (i >= t.size()) return false;
        if (t[i] == ',') {
          i++;
          continue;
        }
        return t[i++] == (obj ? '}' : ']');
      }
    }
    if (literal(t, i, "true")) return out.type = Bool, out.b = true, true;
    if (literal(t, i, "false")) return out.type = Bool, true;
    if (literal(t, i, "null")) return true;
    size_t start = i;
    while (i < t.size() && (isdigit((unsigned char)t[i]) || strchr("+-.eE", t[i]))) i++;
    if (i == start) return false;
    out.type = Number;
    out.n = strtod(t.substr(start, i - start).c_str(), nullptr);
    return true;
  }
};
