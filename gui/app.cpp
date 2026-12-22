// dms settings: a window of native controls (wxWidgets) that reads and
// changes dms through its commands (dms config, dms service), dms beside
// this program.
#include <wx/wx.h>
#include <wx/notebook.h>
#include <wx/dataview.h>
#ifdef __WXQT__
#include <QTreeWidget>
#endif
#include <wx/choicdlg.h>
#include <wx/dirdlg.h>
#include <wx/artprov.h>
#include <wx/fontenum.h>
#include <wx/dcmemory.h>
#include <wx/process.h>
#include <wx/stdpaths.h>
#include <wx/filename.h>
#include <wx/weakref.h>
#include <wx/file.h>
#include <wx/richmsgdlg.h>
#include <algorithm>
#include <ctime>
#include <functional>
#include <map>
#include <memory>
#ifdef __WXMSW__
#include <wx/msw/wrapwin.h>
#include <wx/msw/private.h>
#include <shellapi.h>
#endif

#include "json.h"

#ifndef __WXMSW__
// the window's icon, in the sizes desktops show (Windows: in app.rc)
#define EMBED(name, file)                                                                   \
  __asm__(".section .rodata\n.balign 16\n" #name "_start:\n.incbin \"" file "\"\n" #name \
          "_end:\n.previous\n");                                                           \
  extern "C" const unsigned char name##_start[] __asm__(#name "_start"), name##_end[] __asm__(#name "_end");
EMBED(dms_icon_16, "icons/dms-16.png")
EMBED(dms_icon_32, "icons/dms-32.png")
EMBED(dms_icon_48, "icons/dms-48.png")
EMBED(dms_icon_64, "icons/dms-64.png")
#endif

#ifndef __WXMSW__
// dms in the desktop's menu, with its icon (panels show programs' icons
// by their .desktop files): the user's own, written when missing or when
// this program has moved.
static void desktopEntry() {
  wxString data;
  if (!wxGetEnv("XDG_DATA_HOME", &data) || data.empty()) data = wxGetHomeDir() + "/.local/share";
  wxString exe = wxStandardPaths::Get().GetExecutablePath();
  wxString entry = "[Desktop Entry]\n"
                   "Type=Application\n"
                   "Name=dms\n"
                   "GenericName=Media server\n"
                   "Comment=Share videos and music with TVs on the network\n"
                   "Exec=\"" + exe + "\"\n"
                   "Icon=dms\n"
                   "StartupWMClass=dms\n"
                   "Categories=AudioVideo;Video;Network;\n";
  wxString path = data + "/applications/dms.desktop";
  wxFile f;
  wxString old;
  if (wxFileExists(path) && f.Open(path) && f.ReadAll(&old) && old == entry) return;
  f.Close();
  struct {
    int size;
    const unsigned char *start, *end;
  } icons[] = {{16, dms_icon_16_start, dms_icon_16_end}, {32, dms_icon_32_start, dms_icon_32_end},
               {48, dms_icon_48_start, dms_icon_48_end}, {64, dms_icon_64_start, dms_icon_64_end}};
  for (auto &i : icons) {
    wxString dir = wxString::Format("%s/icons/hicolor/%dx%d/apps", data, i.size, i.size);
    if (!wxFileName::Mkdir(dir, 0755, wxPATH_MKDIR_FULL)) return;
    wxFile png(dir + "/dms.png", wxFile::write);
    if (!png.IsOpened() || !png.Write(i.start, i.end - i.start)) return;
  }
  if (!wxFileName::Mkdir(data + "/applications", 0755, wxPATH_MKDIR_FULL)) return;
  wxFile out(path, wxFile::write);
  if (out.IsOpened()) out.Write(entry, wxConvUTF8);
}
#endif

static wxIconBundle appIcons() {
#ifdef __WXMSW__
  return wxIconBundle("AAAA_DMS", wxGetInstance());
#else
  wxIconBundle icons;
  const unsigned char *pngs[][2] = {{dms_icon_16_start, dms_icon_16_end}, {dms_icon_32_start, dms_icon_32_end},
                                    {dms_icon_48_start, dms_icon_48_end}, {dms_icon_64_start, dms_icon_64_end}};
  for (auto &p : pngs) {
    wxBitmap b = wxBitmap::NewFromPNGData(p[0], p[1] - p[0]);
    if (!b.IsOk()) continue;
    wxIcon i;
    i.CopyFromBitmap(b);
    icons.AddIcon(i);
  }
  return icons;
#endif
}

#define U(s) wxString::FromUTF8(s)

static std::string utf8(const wxString &s) { return std::string(s.utf8_str()); }

// JSON of a string.
static std::string jsonString(const std::string &s) {
  std::string out = "\"";
  for (unsigned char c : s) {
    if (c == '"' || c == '\\') out += '\\', out += c;
    else if (c < 0x20) {
      char buf[8];
      snprintf(buf, sizeof buf, "\\u%04x", c);
      out += buf;
    } else out += c;
  }
  return out + "\"";
}

#include "languages.h"

// ---- dms's config library (gui/lib, Go, linked in; on Linux into the
// launcher): the config read and changed as dms reads it.
extern "C" {
char *dmscfg_read(char *config, char **err);
int dmscfg_apply(char *config, char *changes, char **err);
char *dmscfg_locations(char *config, char **err);
char *dmscfg_devices(char *config, char **err);
char *dmscfg_device_defaults(char *config, char *device, char **err);
int dmscfg_forget_device(char *config, char *device, char **err);
int dmscfg_move_config(char *from, char *to, int retire, char **err);
char *dmscfg_default_name();
char *dmscfg_networks(char *config, char **err);
char *dmscfg_allowed_networks(char *config, char **err);
void dmscfg_free(char *s);
}

// The config file this window changes (see App::OnInit).
static wxString configFile;

static bool configGiven = false; // by -config

// The config file given by -config, "" none.
static wxString configArg(int argc, wxChar **argv) {
  for (int i = 1; i + 1 < argc; i++)
    if (wxString(argv[i]) == "-config") return wxFileName(argv[i + 1]).GetAbsolutePath();
  return "";
}

static bool samePath(const wxString &a, const wxString &b) { return wxFileName(a).SameAs(wxFileName(b)); }

// Whether files can be made in the folder: tried.
static bool canWrite(const wxString &dir) {
  wxLogNull quiet;
  wxString f = wxFileName::CreateTempFileName(dir + wxFILE_SEP_PATH + "dms-gui");
  if (f.empty()) return false;
  wxRemoveFile(f);
  return true;
}

// config.json beside this program: dms's settings kept in its folder.
static wxString besideConfig() {
  wxFileName f(wxStandardPaths::Get().GetExecutablePath());
  f.SetFullName("config.json");
  return f.GetFullPath();
}

// What a library call gave: its result, else its error.
struct LibResult {
  bool ok = false;
  std::string out, err;
};

static LibResult libResult(char *out, char *err) {
  LibResult r;
  r.ok = err == nullptr;
  if (out) r.out = out, dmscfg_free(out);
  if (err) r.err = err, dmscfg_free(err);
  return r;
}

static LibResult readConfig() {
  char *err = nullptr;
  std::string f = utf8(configFile);
  char *out = dmscfg_read(f.data(), &err);
  return libResult(out, err);
}

// Changes the config: a JSON list of {"path", "value"} (set), {"path"}
// (unset) or {"networks", "on"} (AllowedNetworks with names, commented
// out unless on), all or none.
static LibResult applyToConfig(std::string changes) {
  char *err = nullptr;
  std::string f = utf8(configFile);
  dmscfg_apply(f.data(), changes.data(), &err);
  return libResult(nullptr, err);
}

static LibResult knownDevices() {
  char *err = nullptr;
  std::string f = utf8(configFile);
  char *out = dmscfg_devices(f.data(), &err);
  return libResult(out, err);
}

// Takes the device out of the devices file: dms forgets it until it sees
// it again.
static LibResult forgetDevice(std::string device) {
  char *err = nullptr;
  std::string f = utf8(configFile);
  dmscfg_forget_device(f.data(), device.data(), &err);
  return libResult(nullptr, err);
}

static LibResult deviceDefaults(std::string device) {
  char *err = nullptr;
  std::string f = utf8(configFile);
  char *out = dmscfg_device_defaults(f.data(), device.data(), &err);
  return libResult(out, err);
}

// The folder dms keeps its data in by the config file; "" unknown.
static wxString dataFolder(const wxString &config) {
  char *err = nullptr;
  std::string f = utf8(config);
  LibResult r = libResult(dmscfg_locations(f.data(), &err), err);
  Json j;
  if (!r.ok || !Json::parse(r.out, j)) return "";
  return U(j["Data"].str().c_str());
}

// The networks the computer is on, by their routers (netid.Network).
// served: whether dms serves on it by the config file (as dms decides).
struct NetInfo {
  std::string router, gateway, id, iface;
  bool served;
  bool openWifi; // a Wi-Fi without a password: told by its router alone
};

static std::vector<NetInfo> currentNetworks() {
  std::vector<NetInfo> nets;
  char *err = nullptr;
  std::string f = utf8(configFile);
  LibResult r = libResult(dmscfg_networks(f.data(), &err), err);
  Json j;
  if (!r.ok || !Json::parse(r.out, j)) return nets;
  for (auto &n : j.items)
    if (!n["Router"].str().empty())
      nets.push_back({n["Router"].str(), n["Gateway"].str(), n["ID"].str(), n["Interface"].str(), n["Served"].b, n["OpenWifi"].b});
  return nets;
}

// The config's allowed networks (router, name in its comment) and whether
// it has them uncommented (else dms serves on any network).
static bool allowedNetworks(std::vector<std::pair<std::string, std::string>> &networks, bool &present) {
  char *err = nullptr;
  std::string f = utf8(configFile);
  LibResult r = libResult(dmscfg_allowed_networks(f.data(), &err), err);
  Json j;
  if (!r.ok || !Json::parse(r.out, j)) return false;
  for (auto &n : j["Networks"].items) networks.emplace_back(n["MAC"].str(), n["Name"].str());
  present = j["Present"].b;
  return true;
}

static std::string defaultServerName() {
  char *n = dmscfg_default_name();
  std::string s = n;
  dmscfg_free(n);
  return s;
}

static wxString languageName(const std::string &code) {
  for (auto &l : languages)
    if (code == l[0]) return wxString(l[1]) + " (" + code + ")";
  return U(code.c_str());
}

// An arrow button: on Windows a glyph of its icon font (Segoe Fluent
// ---- Sizes. On Windows classic controls keep XP's sizes; they get those of
// today's dialogs (Notepad's): buttons 26 pixels high, of which Windows draws
// 24 (a margin of 1 around); text fields, choices and lists as high as what's
// drawn of a button and with a margin of 1 around them too (edge), so that
// their edges line up with the buttons'. Elsewhere the theme sizes them.

#ifdef __WXMSW__
const int buttonHeight = 26, fieldHeight = 24;
#endif

// The margin around text fields, choices and lists.
static int edge(wxWindow *w) {
#ifdef __WXMSW__
  return w->FromDIP(1);
#else
  (void)w;
  return 0;
#endif
}

static wxButton *button(wxWindow *parent, const wxString &label, wxWindowID id = wxID_ANY) {
  auto *b = new wxButton(parent, id, label);
#ifdef __WXMSW__
  b->SetMinSize(wxSize(std::max(b->GetBestSize().x + b->FromDIP(12), b->FromDIP(80)), b->FromDIP(buttonHeight)));
#endif
  return b;
}

static wxTextCtrl *textField(wxWindow *parent, long style = 0) {
  auto *t = new wxTextCtrl(parent, wxID_ANY, "", wxDefaultPosition, wxDefaultSize, style);
#ifdef __WXMSW__
  t->SetMinSize(wxSize(-1, t->FromDIP(fieldHeight)));
#endif
  return t;
}

#ifdef __WXQT__
// A row as high as the style makes Qt's own lists' rows (wxQt's tables,
// drawn by wx, don't ask it).
static int themeRowHeight() {
  static int h = [] {
    QTreeWidget probe;
    new QTreeWidgetItem(&probe, QStringList{"Ag"});
    probe.ensurePolished();
    return probe.sizeHintForRow(0);
  }();
  return h;
}
#endif

// A table (one column: a list); on Windows rows as high as text fields,
// on Qt as the style's lists.
static wxDataViewListCtrl *table(wxWindow *parent, long style = 0, const wxSize &size = wxDefaultSize) {
  auto *t = new wxDataViewListCtrl(parent, wxID_ANY, wxDefaultPosition, size, style);
#ifdef __WXMSW__
  t->SetRowHeight(t->FromDIP(fieldHeight));
#endif
#ifdef __WXQT__
  // wxQt gives every control the palette's window colour, also this table
  // drawn by wx itself; lists have the base colour
  t->SetBackgroundColour(wxSystemSettings::GetColour(wxSYS_COLOUR_LISTBOX));
  t->SetRowHeight(themeRowHeight());
#endif
  return t;
}

// A choice, on Windows as high as a text field: set natively, as wx leaves
// the system's height for its own default (24 pixels, the system's 23).
class Choice : public wxChoice {
public:
  Choice(wxWindow *parent, int n, const wxString items[])
      : wxChoice(parent, wxID_ANY, wxDefaultPosition, wxDefaultSize, n, items) {
#ifdef __WXMSW__
    // wxChoice's best size was taken while it was created
    InvalidateBestSize();
    SetInitialSize();
    // once created and laid out; the font changes with the DPI, and the
    // height with it
    CallAfter([this] { high(); });
    Bind(wxEVT_DPI_CHANGED, [this](wxDPIChangedEvent &e) {
      e.Skip();
      CallAfter([this] { high(); });
    });
#endif
  }

#ifdef __WXMSW__
protected:
  wxSize DoGetBestSize() const override { return wxSize(wxChoice::DoGetBestSize().x, FromDIP(fieldHeight)); }

private:
  void high() {
    HWND h = GetHwnd();
    RECT r;
    ::GetWindowRect(h, &r);
    LRESULT field = ::SendMessage(h, CB_GETITEMHEIGHT, WPARAM(-1), 0);
    ::SendMessage(h, CB_SETITEMHEIGHT, WPARAM(-1), field + FromDIP(fieldHeight) - (r.bottom - r.top));
  }
#endif
};

// Icons on 11, Segoe MDL2 Assets on 10), else a plain arrow; elsewhere
// the theme's icon.
static wxButton *arrowButton(wxWindow *parent, bool isUp) {
  // square, as high as buttons with text
#ifdef __WXMSW__
  int h = parent->FromDIP(buttonHeight);
#else
  auto *text = new wxButton(parent, wxID_ANY, "Add...");
  int h = text->GetBestSize().y;
  text->Destroy();
#endif
  // chevrons as Windows' own (where its icon font is, as in floe)
  for (const char *face : {"Segoe Fluent Icons", "Segoe MDL2 Assets"}) {
    if (wxFontEnumerator::IsValidFacename(face)) {
      auto *b = new wxButton(parent, wxID_ANY, wxString(wxUniChar(isUp ? 0xE70E : 0xE70D)), wxDefaultPosition,
                             wxDefaultSize, wxBU_EXACTFIT);
      b->SetFont(wxFont(wxFontInfo(9).FaceName(face)));
      b->SetMinSize(wxSize(h, h));
      return b;
    }
  }
#ifdef __WXMSW__
  auto *b = new wxButton(parent, wxID_ANY, U(isUp ? "▲" : "▼"), wxDefaultPosition, wxDefaultSize, wxBU_EXACTFIT);
#else
  // a push button with the theme's arrow icon (arrow-up: a chevron in most
  // themes; go-up is the navigation's), framed as buttons are (an icon-only
  // bitmap button may be drawn flat)
  auto *b = new wxButton(parent, wxID_ANY, "", wxDefaultPosition, wxDefaultSize, wxBU_EXACTFIT);
  wxBitmapBundle icon = wxArtProvider::GetBitmapBundle(isUp ? "arrow-up" : "arrow-down", wxART_BUTTON);
  if (!icon.IsOk()) icon = wxArtProvider::GetBitmapBundle(isUp ? wxART_GO_UP : wxART_GO_DOWN, wxART_BUTTON);
  b->SetBitmap(icon);
#endif
  b->SetMinSize(wxSize(h, h));
  return b;
}

// Up and down arrows, one under the other.
static wxBoxSizer *arrowButtons(wxWindow *parent, wxButton *&up, wxButton *&down) {
  up = arrowButton(parent, true);
  down = arrowButton(parent, false);
  up->SetToolTip("Move up");
  down->SetToolTip("Move down");
  auto *s = new wxBoxSizer(wxVERTICAL);
  s->Add(up);
  s->Add(down, 0, wxTOP, 4);
  return s;
}

// A language picked from all, by typing a part of its name or its code;
// "" when none.
static std::string pickLanguage(wxWindow *parent) {
  wxDialog d(parent, wxID_ANY, "Add a subtitle language", wxDefaultPosition, wxDefaultSize,
             wxDEFAULT_DIALOG_STYLE | wxRESIZE_BORDER);
  auto *s = new wxBoxSizer(wxVERTICAL);
  auto *search = textField(&d, wxTE_PROCESS_ENTER);
  search->SetHint("Search");
  auto *list = new wxListBox(&d, wxID_ANY, wxDefaultPosition, d.FromDIP(wxSize(300, 320)));
  std::vector<int> shown; // indexes into languages
  auto fill = [&] {
    wxString q = search->GetValue().Lower().Trim().Trim(false);
    list->Clear();
    shown.clear();
    // those starting so first, then those having it
    for (int pass = 0; pass < 2; pass++)
      for (int i = 0; i < (int)WXSIZEOF(languages); i++) {
        wxString name = languageName(languages[i][0]).Lower();
        bool starts = name.StartsWith(q);
        if (pass == 0 ? starts : !starts && name.Contains(q)) {
          list->Append(languageName(languages[i][0]));
          shown.push_back(i);
        }
      }
    if (!shown.empty()) list->SetSelection(0);
  };
  fill();
  search->Bind(wxEVT_TEXT, [&](wxCommandEvent &) { fill(); });
  search->Bind(wxEVT_TEXT_ENTER, [&](wxCommandEvent &) {
    if (list->GetSelection() != wxNOT_FOUND) d.EndModal(wxID_OK);
  });
  // the arrows move in the list while typing
  search->Bind(wxEVT_KEY_DOWN, [&](wxKeyEvent &e) {
    int i = list->GetSelection(), n = list->GetCount();
    if (e.GetKeyCode() == WXK_DOWN && i + 1 < n) list->SetSelection(i + 1);
    else if (e.GetKeyCode() == WXK_UP && i > 0) list->SetSelection(i - 1);
    else e.Skip();
  });
  list->Bind(wxEVT_LISTBOX_DCLICK, [&](wxCommandEvent &) { d.EndModal(wxID_OK); });
  s->Add(search, 0, wxEXPAND | wxALL, 10 + edge(&d));
  s->Add(list, 1, wxEXPAND | wxLEFT | wxRIGHT, 10 + edge(&d));
  auto *buttons = new wxStdDialogButtonSizer;
  buttons->AddButton(button(&d, "", wxID_OK));
  buttons->AddButton(button(&d, "", wxID_CANCEL));
  buttons->Realize();
  s->Add(buttons, 0, wxEXPAND | wxALL, 10);
  d.SetSizerAndFit(s);
  search->SetFocus();
  if (d.ShowModal() != wxID_OK || list->GetSelection() == wxNOT_FOUND) return "";
  return languages[shown[list->GetSelection()]][0];
}

// A list of languages in order: add from the list, remove, move up and down
// (arrows from the theme). Buttons beside it (tall windows) or below it. A
// table of one column, as the folders' (the same rows).
class LanguageList : public wxPanel {
  wxDataViewListCtrl *list;
  wxButton *add, *remove, *up, *down;
  std::vector<std::string> codes_;

  // As high as n rows: three show the usual languages, it scrolls with more.
  int rowsHigh(int n) const {
#if defined(__WXMSW__)
    int row = FromDIP(fieldHeight);
#elif defined(__WXQT__)
    int row = themeRowHeight();
#else
    int row = list->GetCharHeight() + FromDIP(8); // about the theme's
#endif
    return n * row + list->GetWindowBorderSize().y;
  }
  void fill() {
    list->DeleteAllItems();
    for (auto &c : codes_) {
      wxVector<wxVariant> row;
      row.push_back(wxVariant(languageName(c)));
      list->AppendItem(row);
    }
  }
  void changed(int select) {
    fill();
    if (select >= 0 && select < (int)codes_.size()) list->SelectRow(select);
    if (onChange) onChange();
  }

public:
  std::function<void()> onChange;

  LanguageList(wxWindow *parent, bool below = false) : wxPanel(parent) {
    list = table(this, wxDV_SINGLE | wxDV_NO_HEADER);
    list->AppendTextColumn("", wxDATAVIEW_CELL_INERT);
    // the column as wide as the list
    list->Bind(wxEVT_SIZE, [this](wxSizeEvent &e) {
      e.Skip();
      list->GetColumn(0)->SetWidth(list->GetClientSize().x);
    });
    add = button(this, "Add...");
    remove = button(this, "Remove");
    auto *arrows = arrowButtons(this, up, down);
    auto *top = new wxBoxSizer(wxHORIZONTAL);
    int e = edge(this);
    top->Add(list, 1, wxEXPAND | wxALL, e);
    if (below) {
      top->Add(arrows, 0, wxLEFT, 6 - e);
      // at least as wide as the buttons under it
      auto w = [](wxWindow *b) { return std::max(b->GetMinSize().x, b->GetBestSize().x); };
      list->SetMinSize(wxSize(w(add) + 6 + w(remove) - e, rowsHigh(3)));
      auto *s = new wxBoxSizer(wxVERTICAL);
      s->Add(top, 1, wxEXPAND);
      auto *b = new wxBoxSizer(wxHORIZONTAL);
      b->Add(add);
      b->Add(remove, 0, wxLEFT, 6);
      s->Add(b, 0, wxTOP, 6 - e);
      SetSizer(s);
    } else {
      auto *b = new wxBoxSizer(wxVERTICAL);
      b->Add(add, 0, wxEXPAND);
      b->Add(remove, 0, wxEXPAND | wxTOP, 4);
      top->Add(b, 0, wxLEFT, 8 - e);
      top->Add(arrows, 0, wxLEFT, 4);
      SetSizer(top);
      list->SetMinSize(wxSize(-1, rowsHigh(3)));
    }
    add->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      std::string code = pickLanguage(this);
      if (code.empty()) return;
      if (std::find(codes_.begin(), codes_.end(), code) != codes_.end()) return;
      codes_.push_back(code);
      changed(codes_.size() - 1);
    });
    remove->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      int i = list->GetSelectedRow();
      if (i == wxNOT_FOUND) return;
      codes_.erase(codes_.begin() + i);
      changed(std::min<int>(i, codes_.size() - 1));
    });
    auto move = [this](int by) {
      int i = list->GetSelectedRow(), j = i + by;
      if (i == wxNOT_FOUND || j < 0 || j >= (int)codes_.size()) return;
      std::swap(codes_[i], codes_[j]);
      changed(j);
    };
    up->Bind(wxEVT_BUTTON, [move](wxCommandEvent &) { move(-1); });
    down->Bind(wxEVT_BUTTON, [move](wxCommandEvent &) { move(1); });
  }
  const std::vector<std::string> &codes() const { return codes_; }
  // How far down a label beside it goes for its text to be level with the
  // first language's (on Windows; the theme's rows elsewhere).
  int labelTop() const {
#ifdef __WXMSW__
    int ch = list->GetCharHeight(), row = FromDIP(fieldHeight);
    return edge(list) + list->GetWindowBorderSize().y / 2 + (row - ch) / 2;
#else
    return 0;
#endif
  }
  wxButton *addButton() const { return add; }
  wxButton *removeButton() const { return remove; }
  void setCodes(const std::vector<std::string> &c) {
    codes_ = c;
    fill();
  }
  void Enable2(bool on) {
    for (wxWindow *w : std::initializer_list<wxWindow *>{list, add, remove, up, down}) w->Enable(on);
  }
};

#ifdef __WXMSW__
// An argument as Windows programs split their command line
// (CommandLineToArgvW): quoted, backslashes before a quote doubled.
static wxString quoteArg(const wxString &arg) {
  wxString out = "\"";
  size_t slashes = 0;
  for (wxUniChar c : arg) {
    if (c == '\\') {
      slashes++;
      continue;
    }
    if (c == '"') out += wxString('\\', slashes * 2 + 1) + "\"";
    else out += wxString('\\', slashes) + c;
    slashes = 0;
  }
  return out + wxString('\\', slashes * 2) + "\"";
}
#endif

typedef std::function<void(int status, const std::string &out, const std::string &err)> Done;

// A command run in the background: its output and error read as they come
// (a full pipe would stop it), done called with its exit code and them, as
// UTF-8.
class Command : public wxProcess {
  Done done;
  std::string out, err;
  wxTimer reader;

  static void drain(wxInputStream *in, std::string &to) {
    char buf[4096];
    while (in && in->CanRead()) {
      in->Read(buf, sizeof buf);
      size_t n = in->LastRead();
      if (n == 0) break;
      to.append(buf, n);
    }
  }

  Command(Done done) : done(std::move(done)) {
    Redirect();
    reader.Bind(wxEVT_TIMER, [this](wxTimerEvent &) {
      drain(GetInputStream(), out);
      drain(GetErrorStream(), err);
    });
    reader.Start(50);
  }

public:
  void OnTerminate(int, int status) override {
    reader.Stop();
    drain(GetInputStream(), out);
    drain(GetErrorStream(), err);
    done(status, out, err);
    delete this;
  }

  // Runs the program with the arguments; done is told when it can't be
  // started too (status -1).
  static void run(const wxString &program, const std::vector<wxString> &args, Done done) {
    auto *p = new Command(done);
#ifdef __WXMSW__
    wxString cmd = quoteArg(program);
    for (auto &a : args) cmd += " " + quoteArg(a);
    long pid = wxExecute(cmd, wxEXEC_ASYNC | wxEXEC_HIDE_CONSOLE, p);
#else
    std::vector<wxString> all{program};
    all.insert(all.end(), args.begin(), args.end());
    std::vector<const wchar_t *> argv;
    for (auto &a : all) argv.push_back(a.wc_str());
    argv.push_back(nullptr);
    long pid = wxExecute(argv.data(), wxEXEC_ASYNC, p);
#endif
    if (pid == 0) {
      p->reader.Stop();
      delete p;
      done(-1, "", utf8("can't run " + program));
    }
  }
};

// The first line of what a command said, for a message.
static wxString firstLine(const std::string &s) {
  wxString t = U(s.c_str());
  t.Trim().Trim(false);
  return t.BeforeFirst('\n');
}

#include "service.h"

// Seconds since 1970 of an RFC 3339 time, as dms writes them
// ("2026-12-05T03:04:38.759+01:00"); 0 if it isn't one.
static time_t parseTime(const std::string &s) {
  int y, mo, d, h, mi, sec;
  if (sscanf(s.c_str(), "%4d-%2d-%2dT%2d:%2d:%2d", &y, &mo, &d, &h, &mi, &sec) != 6) return 0;
  // days since 1970-01-01 (Howard Hinnant's days_from_civil)
  y -= mo <= 2;
  long era = (y >= 0 ? y : y - 399) / 400;
  long yoe = y - era * 400;
  long doy = (153 * (mo + (mo > 2 ? -3 : 9)) + 2) / 5 + d - 1;
  long doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
  long days = era * 146097 + doe - 719468;
  time_t t = days * 86400 + h * 3600 + mi * 60 + sec;
  size_t z = s.find_first_of("Z+-", 19);
  if (z != std::string::npos && s[z] != 'Z') {
    int oh = 0, om = 0;
    sscanf(s.c_str() + z + 1, "%2d:%2d", &oh, &om);
    t -= (s[z] == '+' ? 1 : -1) * (oh * 3600 + om * 60);
  }
  return t;
}

// Whether a device connected in the last two minutes: playing or browsing.
static bool activeNow(const std::string &rfc3339) {
  time_t t = parseTime(rfc3339);
  return t != 0 && time(nullptr) - t < 120;
}

// When a device last connected, for the list: Now, a time today,
// Yesterday and a time, a date and a time; Never.
static wxString lastConnected(const std::string &rfc3339) {
  time_t t = parseTime(rfc3339);
  if (t == 0) return "Never";
  if (activeNow(rfc3339)) return "Now";
  wxDateTime when(t), today = wxDateTime::Today();
  if (when >= today) return when.Format("%H:%M");
  if (when >= today - wxDateSpan::Day()) return "Yesterday " + when.Format("%H:%M");
  return when.FormatDate() + " " + when.Format("%H:%M");
}

// A coloured dot: green running or active, red stopped, grey neither.
static const wxColour green(40, 180, 75), red(215, 50, 45), grey(150, 150, 150);
static wxBitmap dot(int size, const wxColour &colour, double scale = 1) {
  // drawn smooth: each pixel as much of the colour as the circle covers
  // (4x4 samples), on a transparent ground
  int n = int(size * scale + 0.5);
  wxImage img(n, n);
  img.InitAlpha();
  double c = n / 2.0, r = n * 0.32, edge = n * 0.36;
  wxColour rim = colour.ChangeLightness(80);
  for (int y = 0; y < n; y++)
    for (int x = 0; x < n; x++) {
      int in = 0, inner = 0;
      for (int sy = 0; sy < 4; sy++)
        for (int sx = 0; sx < 4; sx++) {
          double dx = x + (sx + 0.5) / 4 - c, dy = y + (sy + 0.5) / 4 - c, d = dx * dx + dy * dy;
          in += d <= edge * edge;
          inner += d <= r * r;
        }
      // a thin darker rim around the colour
      double f = in ? double(inner) / in : 0;
      img.SetRGB(x, y, rim.Red() + (colour.Red() - rim.Red()) * f, rim.Green() + (colour.Green() - rim.Green()) * f,
                 rim.Blue() + (colour.Blue() - rim.Blue()) * f);
      img.SetAlpha(x, y, in * 255 / 16);
    }
  return wxBitmap(img, -1, scale);
}

// A page of what dms tells, asked again while it is shown: every so many
// seconds, and by its Refresh button. Above it: when it was updated.
class LivePage : public wxPanel {
  wxStaticText *updated;
  wxLongLong asked = 0; // ms
  int every;
  bool asking = false;

protected:
  wxBoxSizer *sizer;
  wxStaticText *message;

  // Asks dms; answered is called back.
  virtual void ask(std::function<void()> answered) = 0;

  // Shows dms's complaint; "" hides it.
  void complain(const wxString &m) {
    message->SetLabel(m);
    message->Show(!m.empty());
    Layout();
  }

public:
  LivePage(wxWindow *parent, int everySeconds) : wxPanel(parent), every(everySeconds * 1000) {
    sizer = new wxBoxSizer(wxVERTICAL);
    auto *top = new wxBoxSizer(wxHORIZONTAL);
    message = new wxStaticText(this, wxID_ANY, "");
    message->SetForegroundColour(*wxRED);
    message->Hide();
    top->Add(message, 1, wxALIGN_CENTER_VERTICAL);
    top->AddStretchSpacer();
    updated = new wxStaticText(this, wxID_ANY, "");
    updated->SetToolTip(wxString::Format("Updated every %d seconds while shown.", everySeconds));
    top->Add(updated, 0, wxALIGN_CENTER_VERTICAL);
    auto *refresh = button(this, "Refresh");
    top->Add(refresh, 0, wxLEFT, 8);
    sizer->Add(top, 0, wxEXPAND | wxLEFT | wxRIGHT | wxTOP, 10);
    SetSizer(sizer);
    refresh->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { refreshNow(); });
  }

  // Asks, unless it was asked lately.
  void refresh() {
    if (asked == 0 || wxGetLocalTimeMillis() - asked >= every) refreshNow();
  }
  void refreshNow() {
    if (asking) return;
    asking = true;
    asked = wxGetLocalTimeMillis();
    wxWeakRef<LivePage> self(this); // the window may be closed first
    ask([self] {
      if (!self) return;
      self->asking = false;
      self->updated->SetLabel("Updated " + wxDateTime::Now().Format("%H:%M:%S"));
      self->Layout();
    });
  }
};

// A UUID as dms compares them: lower case, without "uuid:".
static std::string normalizeUUID(std::string u) {
  for (auto &c : u) c = tolower((unsigned char)c);
  return u.compare(0, 5, "uuid:") == 0 ? u.substr(5) : u;
}

// The devices dms has seen (dms service devices).
class DevicesPage : public LivePage {
  wxDataViewListCtrl *list;
  wxStaticBoxSizer *box;
  std::vector<Json> devices;
  std::string selectedKey;
  wxBitmap greenDot, greyDot; // now browsing or playing, or not

public:
  static std::string key(const Json &d) { return d["udn"].str().empty() ? d["address"].str() : d["udn"].str(); }
  static wxString name(const Json &d) {
    std::string n = d["name"].str();
    if (n.empty()) n = d["userAgent"].str();
    if (n.empty()) n = d["udn"].str();
    return U(n.c_str());
  }
  // Devices with their own settings (profiles by Uuid or Ip), shown too
  // when dms hasn't seen them: {"udn", "address", "profiles"}.
  void setOnlyInSettings(const std::vector<Json> &d) {
    onlyInSettings = d;
    fill();
  }
  // Told when another device is selected (nullptr: none).
  std::function<void(const Json *)> onSelect;

private:

  std::vector<Json> seen;          // as dms service devices told
  std::vector<Json> onlyInSettings; // devices with their own settings dms hasn't seen

  void show(int status, const std::string &out, const std::string &err) {
    Json all;
    if (status != 0 || !Json::parse(out, all) || all.type != Json::Array) {
      complain(err.empty() ? wxString("The devices dms has seen can't be read.") : firstLine(err));
      return;
    }
    complain("");
    seen = all.items;
    fill();
  }

  void fill() {
    std::string selected;
    int sel = list->GetSelectedRow();
    if (sel >= 0 && sel < (int)devices.size()) selected = key(devices[sel]);
    devices = seen;
    for (auto &o : onlyInSettings) {
      bool known = false;
      for (auto &d : seen)
        known = known || (!o["udn"].str().empty() ? normalizeUUID(d["udn"].str()) == normalizeUUID(o["udn"].str())
                                                  : d["udn"].str().empty() && d["address"].str() == o["address"].str());
      if (!known) devices.push_back(o);
    }
    list->Freeze();
    list->DeleteAllItems();
    for (size_t i = 0; i < devices.size(); i++) {
      const Json &d = devices[i];
      // one only in the settings: what they say of it (its UUID or address)
      bool onlySet = d["seen"].type == Json::Null;
      wxBitmapBundle icon = onlySet ? wxBitmapBundle() : activeNow(d["connected"].str()) ? greenDot : greyDot;
      wxVector<wxVariant> row;
      row.push_back(wxVariant(wxDataViewIconText(name(d), icon)));
      row.push_back(wxVariant(U(d["model"].str().c_str())));
      row.push_back(wxVariant(U(d["address"].str().c_str())));
      row.push_back(wxVariant(U(d["profiles"].str().c_str())));
      row.push_back(wxVariant(onlySet ? wxString() : lastConnected(d["connected"].str())));
      list->AppendItem(row);
      if (key(d) == selected) list->SelectRow(i);
    }
    static bool preselect = getenv("DMS_GUI_SELECT") != nullptr; // for trying
    if (preselect && atoi(getenv("DMS_GUI_SELECT")) < (int)devices.size()) {
      preselect = false;
      list->SelectRow(atoi(getenv("DMS_GUI_SELECT")));
    }
    list->Thaw();
    selectionChanged();
  }

  // The selected device, if dms has seen it (not one only in the settings).
  bool forgettable() const {
    int sel = list->GetSelectedRow();
    return sel >= 0 && sel < (int)devices.size() && devices[sel]["seen"].type != Json::Null;
  }

  void forget() {
    if (!forgettable()) return;
    const Json &d = devices[list->GetSelectedRow()];
    LibResult r = forgetDevice(d["udn"].str().empty() ? d["address"].str() : d["udn"].str());
    if (!r.ok) {
      wxMessageBox("The device couldn't be forgotten. " + firstLine(r.err), "dms", wxOK | wxICON_ERROR, this);
      return;
    }
    refreshNow();
  }

  void selectionChanged() {
    int sel = list->GetSelectedRow();
    const Json *d = sel >= 0 && sel < (int)devices.size() ? &devices[sel] : nullptr;
    box->GetStaticBox()->SetLabel(d ? name(*d) : wxString("No device selected"));
    std::string k = d ? key(*d) : "";
    if (k != selectedKey) {
      selectedKey = k;
      if (onSelect) onSelect(d);
    }
  }

protected:
  void ask(std::function<void()> answered) override {
    LibResult r = knownDevices();
    show(r.ok ? 0 : 1, r.out, r.err);
    answered();
  }

public:
  DevicesPage(wxWindow *parent, std::function<void(wxStaticBoxSizer *)> settings) : LivePage(parent, 30) {
    list = table(this, wxDV_SINGLE, wxSize(-1, 130));
    int h = list->GetCharHeight();
    greenDot = dot(h, green);
    greyDot = dot(h, grey);
    list->AppendIconTextColumn("Name", wxDATAVIEW_CELL_INERT, 180);
    list->AppendTextColumn("Model", wxDATAVIEW_CELL_INERT, 100);
    list->AppendTextColumn("Address", wxDATAVIEW_CELL_INERT, 100);
    list->AppendTextColumn("Profiles", wxDATAVIEW_CELL_INERT, 150);
    list->AppendTextColumn("Last connected", wxDATAVIEW_CELL_INERT, 110);
    list->SetToolTip("Devices dms has seen. Green ones are browsing or playing now.\n"
                     "Delete forgets one until it is seen again.");
    sizer->Add(list, 0, wxEXPAND | wxALL, 10 + edge(this));
    box = new wxStaticBoxSizer(wxVERTICAL, this, "No device selected");
    settings(box);
    sizer->Add(box, 0, wxEXPAND | wxLEFT | wxRIGHT, 10);
    list->Bind(wxEVT_DATAVIEW_SELECTION_CHANGED, [this](wxDataViewEvent &) { selectionChanged(); });
    // forgetting a device: Delete, or from its menu
    Bind(wxEVT_CHAR_HOOK, [this](wxKeyEvent &e) {
      wxWindow *f = wxWindow::FindFocus();
      if (e.GetKeyCode() == WXK_DELETE && f && (f == list || f->GetParent() == list)) forget();
      else e.Skip();
    });
    list->Bind(wxEVT_DATAVIEW_ITEM_CONTEXT_MENU, [this](wxDataViewEvent &e) {
      if (!e.GetItem().IsOk()) return;
      list->Select(e.GetItem());
      selectionChanged();
      wxMenu menu;
      menu.Append(wxID_DELETE, "Forget\tDel", "Take it out of the list until dms sees it again");
      menu.Enable(wxID_DELETE, forgettable());
      if (list->GetPopupMenuSelectionFromUser(menu) == wxID_DELETE) forget();
    });
  }
};

// The service's last log lines (dms service log).
class LogPage : public LivePage {
  wxTextCtrl *text;
  std::string shown;

protected:
  void ask(std::function<void()> answered) override {
    wxWeakRef<LogPage> self(this);
    service::log(500, [self, answered](bool ok, const std::string &out) {
      if (!self) return;
      if (!ok) self->complain("The service's log can't be read. " + firstLine(out));
      else {
        self->complain("");
        if (out != self->shown) {
          self->shown = out;
          self->text->ChangeValue(U(out.c_str()));
          self->text->ShowPosition(self->text->GetLastPosition());
        }
      }
      answered();
    });
  }

public:
  LogPage(wxWindow *parent) : LivePage(parent, 10) {
    text = new wxTextCtrl(this, wxID_ANY, "", wxDefaultPosition, wxDefaultSize,
                          wxTE_MULTILINE | wxTE_READONLY | wxHSCROLL | wxTE_DONTWRAP);
    text->SetFont(wxFont(wxFontInfo(9).Family(wxFONTFAMILY_TELETYPE)));
    sizer->Add(text, 1, wxEXPAND | wxALL, 10 + edge(this));
    debug = new wxCheckBox(this, wxID_ANY, "Log every request for a video");
    debug->SetToolTip("When each part of a video was asked for and sent: to see what a TV did\n"
                      "(when it stopped, say). The log is kept small: older lines go.");
    sizer->Add(debug, 0, wxLEFT | wxRIGHT | wxBOTTOM, 10);
  }
  wxCheckBox *debug; // LogLevel debug
};

// The config file the window changes: -config's, else the installed
// service's (what runs), else config.json beside this program (the
// settings kept in its folder), else the default.
static wxString chooseConfig() {
  if (configGiven) return configFile;
  wxString c = service::installedConfig();
  if (c.empty() && wxFileExists(besideConfig())) c = besideConfig();
  return c.empty() ? service::defaultConfig() : c;
}

// The settings the window changes, as the config has them.
struct Settings {
  std::string friendlyName, charset;
  std::vector<std::string> languages; // of the profile for all devices
  std::vector<std::pair<std::string, std::string>> folders; // folder, display name
  // served on any network (no AllowedNetworks, or commented out), else
  // on those allowed (AllowedNetworks)
  bool anyNetwork = true;
  bool markLastPlayed = false;
  // the audio, of the profile for all devices
  bool preferOriginal = false;
  std::vector<std::string> audioPreferred, audioAvoided;
  bool debugLog = false; // LogLevel debug
  std::vector<std::pair<std::string, std::string>> networks; // router, name
  bool inPath = false, inFolders = false; // where the config has the folders
  bool operator==(const Settings &o) const {
    return friendlyName == o.friendlyName && charset == o.charset && languages == o.languages && folders == o.folders &&
           anyNetwork == o.anyNetwork && networks == o.networks && markLastPlayed == o.markLastPlayed &&
           preferOriginal == o.preferOriginal && audioPreferred == o.audioPreferred &&
           audioAvoided == o.audioAvoided && debugLog == o.debugLog;
  }
  bool operator!=(const Settings &o) const { return !(*this == o); }
  // One folder, unnamed: its content, as Path; else Folders.
  bool folderAsPath() const { return folders.size() == 1 && folders[0].second.empty(); }
};

// A device's own settings: a profile for it alone (Uuid, else Ip).
struct DeviceSettings {
  bool ownLanguages = false;
  std::vector<std::string> languages;
  int original = 0; // default, on, off
  bool ownPreferred = false, ownAvoided = false;
  std::vector<std::string> audioPreferred, audioAvoided;
  int transcode = 0; // default, on, off
  int burnIn = 0;    // default, image, all, none
  int plain = 0;     // default, on, off
  int lineBreak = 0; // default, as in the file, cr, lf
  bool remove = false; // its own settings removed, all of them
  bool operator==(const DeviceSettings &o) const {
    return ownLanguages == o.ownLanguages && (!ownLanguages || languages == o.languages) &&
           original == o.original && ownPreferred == o.ownPreferred &&
           (!ownPreferred || audioPreferred == o.audioPreferred) && ownAvoided == o.ownAvoided &&
           (!ownAvoided || audioAvoided == o.audioAvoided) && transcode == o.transcode && burnIn == o.burnIn &&
           plain == o.plain && lineBreak == o.lineBreak && remove == o.remove;
  }
  bool operator!=(const DeviceSettings &o) const { return !(*this == o); }
  bool defaults() const { return *this == DeviceSettings(); }
};
static const char *burnInValues[] = {"", "image", "all", "none"};
static const char *lineBreakValues[] = {nullptr, "", "cr", "lf"};

// A device as the Devices page told it.
struct DeviceRef {
  std::string udn, address, name;
};


// A profile's selectors: one with none is for all devices.
static const char *selectors[] = {"userAgent", "manufacturer", "modelName", "modelNumber",
                                  "friendlyName", "priority", "uuid", "ip"};

class Frame : public wxFrame {
  wxNotebook *nb;
  DevicesPage *devicesPage;
  LogPage *logPage;
  wxTimer ticker;
  int ticks = 0;

  // the service bar
  wxPanel *root; // the window's controls
  wxStaticBitmap *light;
  wxColour lightColour = grey;
  wxStaticText *state;
  wxButton *startStopB, *restartB, *installB;
  std::string status; // as service::status tells it
  bool busy = false;  // a service action running
  wxPanel *restartBar;
  wxButton *restartNow;
  wxStaticText *fwState; // what the firewall does to dms
  wxButton *fwB;
  wxSizer *fwRow;
#ifdef __WXMSW__
  service::Firewall fw;
#else
  service::Firewalld fwd; // as last asked
  bool fwdAsking = false;
#endif

  // the settings
  wxTextCtrl *name;
  LanguageList *langs;
  wxChoice *charset;
  wxDataViewListCtrl *folders;
  // the networks served on
  wxCheckBox *preferOriginal;
  LanguageList *audioPref, *audioAvoid;
  wxCheckBox *anyNet; // not only on those listed
  wxCheckBox *markLast; // MarkLastPlayed
  wxDataViewListCtrl *nets; // name, router
  wxButton *removeNet;
  wxStaticText *netState; // the computer's network not allowed: saying so
  wxButton *addNet;       // and allowing it
  std::vector<NetInfo> nowNets; // the computer's, as last asked
  wxButton *saveB;
  std::vector<wxButton *> sideButtons; // beside the lists of the Sharing page
  Settings saved;
  std::string allProfile; // the config's profile for all devices; "" none yet
  bool loaded = false, saving = false, closeAfterSave = false;
  Json config; // as last read

  // the selected device's settings
  wxStaticBox *devBox;
  wxCheckBox *devUseDefaults, *devPrefDefaults, *devAvoidDefaults;
  LanguageList *devLangs, *devAudioPref, *devAudioAvoid;
  wxChoice *devOriginal, *devTranscode, *devBurnIn, *devPlain, *devLineBreak;
  wxButton *devRemove;
  std::string devKey; // the device shown; "" none
  std::map<std::string, DeviceRef> devRefs;
  std::map<std::string, DeviceSettings> devEdits; // by device, as changed

  void field(wxWindow *parent, wxFlexGridSizer *g, const wxString &label, wxWindow *ctrl, const wxString &tip,
             int flag = wxALIGN_CENTER_VERTICAL, int border = 0) {
    auto *l = new wxStaticText(parent, wxID_ANY, label);
    l->SetToolTip(tip);
    ctrl->SetToolTip(tip);
    g->Add(l, 0, flag, border);
    bool boxed = wxDynamicCast(ctrl, wxTextCtrl) || wxDynamicCast(ctrl, wxChoice);
    g->Add(ctrl, 1, wxEXPAND | wxALL, boxed ? edge(ctrl) : 0);
  }


  // Pages showing what dms tells are asked only while shown.
  void maybeRefresh() {
    if (!IsShown() || IsIconized()) return;
    if (nb->GetCurrentPage() == devicesPage) devicesPage->refresh();
    if (nb->GetCurrentPage() == logPage) logPage->refresh();
  }

  // ---- the dms service

  bool installed() const { return status == "running" || status == "stopped"; }
  bool running() const { return status == "running"; }

  // The window's controls laid out again (a row shown or hidden), the
  // tabs drawn again: they weren't after (Windows).
  void relayout() {
    // as big as all it holds: a row shown makes it taller
    wxSize best = root->GetBestSize(), now = GetClientSize();
#ifdef __WXQT__
    // wxQt sizes the tabs as their page and tab bar, without the frame the
    // style draws around the page: what's missing, measured once shown
    if (wxWindow *page = nb->GetCurrentPage(); page && page->GetSize().x > 0) {
      wxSize miss = nb->GetSize() - nb->CalcSizeFromPage(page->GetSize());
      best += wxSize(std::max(0, miss.x), std::max(0, miss.y));
    }
#endif
    SetMinClientSize(best);
    if (now.y < best.y || now.x < best.x) SetClientSize(wxSize(std::max(now.x, best.x), std::max(now.y, best.y)));
    root->Layout();
    nb->Refresh();
  }

  void showStatus() {
    bool known = !status.empty();
    bool unsupported = status.compare(0, 11, "unsupported") == 0;
    bool unknown = known && !installed() && status != "not installed" && !unsupported;
    if (installed()) state->SetLabel(running() ? "dms is running as a service" : "dms is installed as a service, stopped");
    else if (unknown) state->SetLabel("The service's state is unknown");
    else if (unsupported) state->SetLabel("dms can't be installed as a service here");
    else state->SetLabel(known ? "dms is not installed as a service" : "");
    wxString svcConfig = installed() ? service::installedConfig() : wxString();
    state->SetToolTip(installed()       ? service::installedDms() + "\nSettings: " + svcConfig + "\nData: " +
                                              dataFolder(svcConfig)
                      : unknown         ? U(("The service's state can't be read. " + status).c_str())
                      : unsupported     ? U(status.substr(status.find(':') + 1).c_str()).Trim(false)
                      : wxString("Install it to have dms started with the computer."));
    int h = state->GetCharHeight();
    const wxColour &c = running() ? green : known && !unknown && !unsupported ? red : grey;
    if (c != lightColour) {
      // the old one's edges stay where a transparent bitmap is put
      // over it (Windows): the background drawn again
      lightColour = c;
      light->SetBitmap(dot(h, c, GetContentScaleFactor()));
      light->Refresh();
    }
    startStopB->SetLabel(running() ? "Stop" : "Start");
    startStopB->Enable(!busy && installed());
    restartB->Enable(!busy && running());
    installB->SetLabel(installed() ? "Uninstall" : "Install");
    installB->Enable(!busy && (installed() || status == "not installed"));
    installB->SetToolTip(installed() ? wxString("Remove the service; settings and data stay.")
                                     : "Install dms as a service, started with the computer.");
    if (!running()) restartBar->Hide();
    relayout(); // the bar is the panel's
  }

  // Whether the settings are in this program's folder.
  bool here() const { return samePath(configFile, besideConfig()); }

  // Unsaved changes saved, for the service to run with them; false: not
  // saved.
  bool saveFirst() { return !unsaved() || save(); }

#ifdef __WXMSW__
  // The networks of the profiles, as words: "a public network" ("public
  // network" without the article).
  static wxString networks(long p, bool article = true) {
    wxString s;
    if (p & service::fwPrivate) s += ", private";
    if (p & service::fwPublic) s += ", public";
    if (p & service::fwDomain) s += ", domain";
    if (s.empty()) return "no network";
    s = s.Mid(2);
    int last = s.Find(',', true);
    if (last == wxNOT_FOUND) return (article ? "a " : "") + s + " network";
    return s.Left(last) + " and" + s.Mid(last + 1) + " networks";
  }

  void showFirewall() {
    fw = service::firewall();
    long guarded = fw.current & fw.enabled;
    bool bad = fw.error.empty() && guarded && !fw.letsIn();
    fwState->SetLabel(!fw.error.empty() ? wxString("The firewall's settings can't be read.")
                      : !fw.current     ? wxString("This computer isn't on a network.")
                      : !guarded        ? "Windows Defender Firewall is off on this " + networks(fw.current, false) + "."
                      : bad ? "The firewall blocks dms on this " + networks(fw.current, false) +
                                  ", so devices don't see it."
                            : "The firewall allows dms on this " + networks(fw.current, false) + ".");
    fwState->SetForegroundColour(bad ? *wxRED : wxSystemSettings::GetColour(wxSYS_COLOUR_WINDOWTEXT));
    fwState->SetToolTip(!fw.error.empty() ? U(fw.error.c_str())
                                          : (fw.allowed ? "dms is allowed on " + networks(fw.allowed) + ". "
                                                        : wxString("dms isn't allowed on any network. ")) +
                                                (fw.current ? "This computer is on " + networks(fw.current) + "."
                                                            : wxString("This computer isn't on a network.")));
    // no rule yet: one made for private networks at once; else changed
    fwB->SetLabel(fw.allowed ? "Firewall..." : "Allow access");
    fwB->SetToolTip(fw.allowed ? wxString() : "Allow dms on private networks, then choose others.");
    fwB->Enable(fw.error.empty() && !busy);
    relayout();
  }

  // The networks the firewall is to allow dms on, as the user picks them
  // from those it does (false: cancelled).
  bool pickFirewall(long &picked) {
    wxDialog d(this, wxID_ANY, "Firewall");
    auto *s = new wxBoxSizer(wxVERTICAL);
    auto *intro = new wxStaticText(&d, wxID_ANY, "Allow dms on these networks, so that devices on them reach it. "
                                                 "Always from the local network only, not the internet.");
    intro->Wrap(d.FromDIP(420));
    s->Add(intro, 0, wxALL, 12);
    long offered = fw.allowed;
    // the kinds as Windows 11 tells them: it makes even home networks public
    auto *priv = new wxCheckBox(&d, wxID_ANY, "Private networks (trusted)");
    auto *pub = new wxCheckBox(&d, wxID_ANY, "Public networks (Windows 11's default, at home too)");
    priv->SetValue(offered & service::fwPrivate);
    pub->SetValue(offered & service::fwPublic);
    s->Add(priv, 0, wxLEFT | wxRIGHT, 12);
    s->Add(pub, 0, wxLEFT | wxRIGHT | wxTOP, 12);
    // domain networks (an organisation's, its computers joined to its
    // domain) only on one; else kept as they are
    wxCheckBox *dom = nullptr;
    if (fw.current & service::fwDomain) {
      dom = new wxCheckBox(&d, wxID_ANY, "Domain networks");
      dom->SetValue(offered & service::fwDomain);
      s->Add(dom, 0, wxLEFT | wxRIGHT | wxTOP, 12);
    }
    // on a public network, public ones ticked and dms on any network: an
    // orange warning that it is served in every one, with where to keep it
    // to those chosen (it may be wanted: not red)
    bool warnable = (fw.current & service::fwPublic) && anyNet->GetValue();
    auto *warn = new wxBoxSizer(wxHORIZONTAL);
    wxString face;
    for (const char *f : {"Segoe Fluent Icons", "Segoe MDL2 Assets"})
      if (face.empty() && wxFontEnumerator::IsValidFacename(f)) face = f;
    auto *icon = new wxStaticText(&d, wxID_ANY, face.empty() ? U("\u26A0") : wxString(wxUniChar(0xE7BA)));
    if (!face.empty()) icon->SetFont(wxFont(wxFontInfo(11).FaceName(face)));
    icon->SetForegroundColour(wxColour(0xD2, 0x92, 0x00));
    warn->Add(icon, 0, wxTOP, d.FromDIP(2));
    auto *warnText = new wxStaticText(&d, wxID_ANY,
                                      U("dms is served on every public network this computer joins. To have it "
                                        "served only on networks chosen (at home, say), untick \u201CServe on any "
                                        "network\u201D on the \u201CSharing\u201D tab."));
    warnText->Wrap(d.FromDIP(390));
    warn->Add(warnText, 1, wxLEFT, 8);
    s->Add(warn, 0, wxEXPAND | wxLEFT | wxRIGHT | wxTOP, 12);
    auto showWarning = [&] {
      s->Show(warn, warnable && pub->GetValue());
      d.Layout();
      d.Fit();
    };
    pub->Bind(wxEVT_CHECKBOX, [&](wxCommandEvent &) { showWarning(); });
    auto *buttons = new wxStdDialogButtonSizer;
    buttons->AddButton(button(&d, "Save", wxID_OK));
    buttons->AddButton(button(&d, "Cancel", wxID_CANCEL));
    buttons->Realize();
    s->Add(buttons, 0, wxEXPAND | wxALL, 12);
    d.SetSizer(s);
    showWarning();
    if (d.ShowModal() != wxID_OK) return false;
    picked = (priv->GetValue() ? service::fwPrivate : 0) | (pub->GetValue() ? service::fwPublic : 0) |
             (dom ? (dom->GetValue() ? service::fwDomain : 0) : fw.allowed & service::fwDomain);
    return true;
  }

  // No rule yet: one for private networks, the window then shown on a
  // public network to change it; else the window.
  void firewallDialog() {
    if (fw.allowed) {
      long p;
      if (pickFirewall(p) && p != fw.allowed) setFirewall(p, false);
      return;
    }
    setFirewall(service::fwPrivate, true);
  }

  void setFirewall(long profiles, bool thenWindow) {
    busy = true;
    showStatus();
    wxWeakRef<Frame> self(this);
    service::setFirewallElevated(profiles, [self, thenWindow](const std::string &err) {
      if (!self) return;
      self->busy = false;
      if (!err.empty() && err != "cancelled")
        wxMessageBox("The firewall couldn't be changed. " + firstLine(err), "dms", wxOK | wxICON_ERROR, self);
      self->showStatus();
      self->showFirewall();
      if (err.empty() && thenWindow) self->offerPublic();
    });
  }

  // dms just allowed on private networks, this computer on a public one
  // still blocked: the window, to allow it there too.
  void offerPublic() {
    long current = fw.current & fw.enabled;
    if (!fw.allowed || !(current & service::fwPublic) || (fw.allowed & service::fwPublic)) return;
    wxWeakRef<Frame> self(this);
    CallAfter([self] {
      if (!self) return;
      self->Raise(); // to the front again after UAC, the window over it
      self->firewallDialog();
    });
  }
#else
  // dms's port, as the config has it (Http: [address]:port)
  long dmsPort() const {
    long p;
    return U(config["http"].str().c_str()).AfterLast(':').ToLong(&p) && p > 0 ? p : 1338;
  }

  // firewalld's zones, as words: "public zone", "home and public zones".
  static wxString zones(const std::vector<wxString> &z) {
    wxString s;
    for (size_t i = 0; i < z.size(); i++) s += (i == 0 ? "" : i + 1 == z.size() ? " and " : ", ") + z[i];
    return s + (z.size() == 1 ? " zone" : " zones");
  }

  // firewalld, where it runs (the row hidden elsewhere).
  void showFirewall() {
    if (fwdAsking) return;
    fwdAsking = true;
    wxWeakRef<Frame> self(this);
    service::firewalld(dmsPort(), [self](const service::Firewalld &f) {
      if (!self) return;
      self->fwdAsking = false;
      self->fwd = f;
      bool bad = !f.blocking.empty();
      self->fwState->SetLabel(bad ? "firewalld blocks dms in the " + zones(f.blocking) + ", so devices don't see it."
                                  : "firewalld allows dms in the " + zones(f.zones) + ".");
      self->fwState->SetForegroundColour(bad ? *wxRED : wxSystemSettings::GetColour(wxSYS_COLOUR_WINDOWTEXT));
      self->fwState->SetToolTip(wxString::Format("Port %ld (TCP) and SSDP (UDP 1900).",
                                                 self->dmsPort()));
      // the row first: showing it shows the button too
      self->root->GetSizer()->Show(self->fwRow, f.running && !f.zones.empty());
      self->fwB->Show(bad);
      self->fwB->Enable(!self->busy);
      self->relayout();
    });
  }

  // Allow access: dms's port and SSDP let in on the blocking zones.
  void firewallDialog() {
    busy = true;
    showStatus();
    wxWeakRef<Frame> self(this);
    service::allowFirewalld(dmsPort(), fwd.blocking, [self](const std::string &err) {
      if (!self) return;
      self->busy = false;
      if (!err.empty() && err != "cancelled")
        wxMessageBox("firewalld couldn't be changed. " + firstLine(err), "dms", wxOK | wxICON_ERROR, self);
      self->showStatus();
      self->showFirewall();
    });
  }
#endif

  void askStatus() {
    showFirewall();
    nowNets = currentNetworks();
    showNetworks();
    wxWeakRef<Frame> self(this);
    service::status([self](const std::string &s) {
      if (!self || s == self->status) return;
      self->status = s;
      self->showStatus();
    });
  }

  // Starts, stops or restarts the service.
  void control(const wxString &action) { serviceAction(utf8(action)); }

  void serviceAction(const std::string &action) {
    if (action != "stop" && !saveFirst()) return;
    busy = true;
    showStatus();
    wxWeakRef<Frame> self(this);
    service::act(action, configFile, [self, action](const std::string &err) {
      if (!self) return;
      self->busy = false;
      if (!err.empty() && err != "cancelled") {
        std::string done = action == "start" ? "started" : action == "stop" ? "stopped" : action == "restart" ? "restarted"
                           : action == "install" ? "installed" : "uninstalled";
        wxMessageBox(U(("The service couldn't be " + done + ". ").c_str()) + firstLine(err), "dms",
                     wxOK | wxICON_ERROR, self);
      }
      if (err.empty() && action != "stop" && action != "uninstall") self->restartBar->Hide();
      if (action == "install") self->load(); // as installing made it
#ifdef __WXMSW__
      // installing allowed dms on private networks
      if (err.empty() && action == "install") {
        self->showFirewall();
        self->offerPublic();
      }
#endif
      if (err.empty() && action.compare(0, 9, "uninstall") == 0) {
        // the settings as without the service
        wxString c = chooseConfig();
        if (!samePath(c, configFile)) {
          configFile = c;
          self->load();
        }
      }
      self->showFirewall();
      self->showStatus();
      self->askStatus();
    });
  }

  // Installs the service and starts it: the config made first, as this
  // user, with no folder shared yet (and on Windows dms's data beside it,
  // where this user can read it too).
  // Asks where the service's settings and data are to be kept: the
  // default place or this program's folder (if it can be written to; else,
  // or given by -config, not asked). false: cancelled.
  bool askWhere(bool &toHere) {
    toHere = here();
    wxString dir = wxFileName(besideConfig()).GetPath();
    if (configGiven || !canWrite(dir)) return true;
    wxDialog d(this, wxID_ANY, "dms");
    auto *s = new wxBoxSizer(wxVERTICAL);
    s->Add(new wxStaticText(&d, wxID_ANY, "Install dms as a service, started with the computer."), 0, wxALL, 12);
    s->Add(new wxStaticText(&d, wxID_ANY, "Keep its settings and data"), 0, wxLEFT | wxRIGHT, 12);
    auto *def = new wxRadioButton(&d, wxID_ANY, "in " + wxFileName(service::defaultConfig()).GetPath(),
                                  wxDefaultPosition, wxDefaultSize, wxRB_GROUP);
    auto *beside = new wxRadioButton(&d, wxID_ANY, "in this folder: " + dir);
    (toHere ? beside : def)->SetValue(true);
    s->Add(def, 0, wxLEFT | wxRIGHT | wxTOP, 12);
    s->AddSpacer(6);
    s->Add(beside, 0, wxLEFT | wxRIGHT, 12);
    auto *bs = new wxBoxSizer(wxHORIZONTAL);
    bs->AddStretchSpacer();
    auto *ok = button(&d, "Install", wxID_OK);
    auto *cancel = button(&d, "Cancel", wxID_CANCEL);
    bs->Add(ok);
    bs->Add(cancel, 0, wxLEFT, 6);
    s->Add(bs, 0, wxEXPAND | wxALL, 12);
    ok->SetDefault();
    d.SetSizerAndFit(s);
    d.CentreOnParent();
    if (d.ShowModal() != wxID_OK) return false;
    toHere = beside->GetValue();
    return true;
  }

  // Moves the settings to this program's folder (toHere), else to the
  // default place, with the data beside them; the ones here set aside
  // when leaving (else they'd be taken again). Unsaved changes saved
  // first, where the settings are (if there yet). false: not moved.
  bool moveSettings(bool toHere) {
    if (toHere == here()) return true;
    wxString to = toHere ? besideConfig() : service::defaultConfig();
    if (!wxFileExists(configFile)) {
      configFile = to; // made there
      return true;
    }
    if (!saveFirst()) return false;
    std::string from = utf8(configFile), t = utf8(to);
    char *err = nullptr;
    dmscfg_move_config(from.data(), t.data(), toHere ? 0 : 1, &err);
    LibResult r = libResult(nullptr, err);
    if (!r.ok) {
      wxMessageBox("The settings couldn't be moved. " + firstLine(r.err), "dms", wxOK | wxICON_ERROR, this);
      return false;
    }
    configFile = to;
    load();
    return true;
  }

  void install() {
    bool toHere;
    if (!askWhere(toHere) || !moveSettings(toHere) || !saveFirst()) return;
    std::string changes;
    if (!wxFileExists(configFile)) {
      changes = changesOf(newConfigCommands(current()));
      changes = changes.substr(1, changes.size() - 2); // the list's items
    }
#ifdef __WXMSW__
    else if (config["dataPath"].type == Json::Null) {
      wxString dataPath = wxFileName(configFile).GetPath().IsSameAs(service::folder(), false) ? wxString(".")
                                                                                               : service::folder();
      changes += (changes.empty() ? "" : ", ") + std::string("{\"path\": \"dataPath\", \"value\": ") +
                 jsonString(utf8(dataPath)) + "}";
    }
#endif
    if (!changes.empty()) {
      LibResult r = applyToConfig("[" + changes + "]");
      if (!r.ok) {
        wxMessageBox("The service couldn't be installed. " + firstLine(r.err), "dms", wxOK | wxICON_ERROR, this);
        return;
      }
    }
#ifdef __WXMSW__
    // dms allowed on private networks; where it is already, kept
    service::installFirewall = fw.allowed ? fw.allowed : service::fwPrivate;
#endif
    serviceAction("install");
  }

  // ---- a device's settings

  // The device's own profile in the config: its name and settings; "" none.
  std::pair<std::string, const Json *> ownProfile(const DeviceRef &d) const {
    for (auto &p : config["profiles"].members) {
      const Json &uuid = p.second["uuid"], &ip = p.second["ip"];
      if (!d.udn.empty() && uuid.type == Json::String && normalizeUUID(uuid.s) == normalizeUUID(d.udn))
        return {p.first, &p.second};
      if (d.udn.empty() && ip.type == Json::String && ip.s == d.address) return {p.first, &p.second};
    }
    return {"", nullptr};
  }

  DeviceSettings savedDevice(const std::string &key) const {
    DeviceSettings ds;
    auto r = devRefs.find(key);
    if (r == devRefs.end()) return ds;
    const Json *p = ownProfile(r->second).second;
    if (!p) return ds;
    const Json &l = (*p)["preferredSubtitleLanguages"];
    if (l.type == Json::Array) {
      ds.ownLanguages = true;
      for (auto &c : l.items) ds.languages.push_back(c.str());
    }
    const Json &ap = (*p)["preferredAudioLanguages"], &aa = (*p)["avoidedAudioLanguages"];
    if (ap.type == Json::Array) {
      ds.ownPreferred = true;
      for (auto &c : ap.items) ds.audioPreferred.push_back(c.str());
    }
    if (aa.type == Json::Array) {
      ds.ownAvoided = true;
      for (auto &c : aa.items) ds.audioAvoided.push_back(c.str());
    }
    if ((*p)["preferOriginalAudio"].type == Json::Bool) ds.original = (*p)["preferOriginalAudio"].b ? 1 : 2;
    if ((*p)["plainSubtitles"].type == Json::Bool) ds.plain = (*p)["plainSubtitles"].b ? 1 : 2;
    const Json &lb = (*p)["embeddedSubtitleLineBreak"];
    for (int i = 1; i < 4; i++)
      if (lb.type == Json::String && lb.s == lineBreakValues[i]) ds.lineBreak = i;
    const Json &t = (*p)["transcode"];
    if (t["enabled"].type == Json::Bool) ds.transcode = t["enabled"].b ? 1 : 2;
    for (int i = 1; i < 4; i++)
      if (t["burnInSubtitles"].str() == burnInValues[i]) ds.burnIn = i;
    return ds;
  }

  DeviceSettings shownDevice() const {
    DeviceSettings ds;
    ds.ownLanguages = !devUseDefaults->GetValue();
    if (ds.ownLanguages) ds.languages = devLangs->codes();
    ds.original = devOriginal->GetSelection();
    ds.ownPreferred = !devPrefDefaults->GetValue();
    if (ds.ownPreferred) ds.audioPreferred = devAudioPref->codes();
    ds.ownAvoided = !devAvoidDefaults->GetValue();
    if (ds.ownAvoided) ds.audioAvoided = devAudioAvoid->codes();
    ds.transcode = devTranscode->GetSelection();
    ds.burnIn = devBurnIn->GetSelection();
    ds.plain = devPlain->GetSelection();
    ds.lineBreak = devLineBreak->GetSelection();
    return ds;
  }

  // "Use defaults (Czech, English)": the languages for all devices.
  // What the shown device gets without its own settings, as the Default
  // choices; until told, the languages for all devices.
  Json devDefaults;

  void askDeviceDefaults() {
    devDefaults = Json();
    // until told: what the settings for all devices say
    devOriginal->SetString(0, preferOriginal->GetValue() ? "Default (on)" : "Default (off)");
    devPlain->SetString(0, "Default");
    devLineBreak->SetString(0, "Default");
    showDefaultLanguages();
    if (devKey.empty()) return;
    LibResult r = deviceDefaults(devKey);
    Json d;
    if (!r.ok || !Json::parse(r.out, d)) return;
    devDefaults = d;
    devTranscode->SetString(0, d["transcode"].b ? "Default (on)" : "Default (off)");
    std::string b = d["burnInSubtitles"].str();
    devBurnIn->SetString(0, b == "all" ? "Default (all)" : b == "none" ? "Default (none)" : "Default (image only)");
    devOriginal->SetString(0, d["preferOriginalAudio"].b ? "Default (on)" : "Default (off)");
    devPlain->SetString(0, d["plainSubtitles"].b ? "Default (on)" : "Default (off)");
    std::string lb = d["embeddedSubtitleLineBreak"].str();
    devLineBreak->SetString(0, lb == "cr" ? "Default (CR)" : lb == "lf" ? "Default (LF)" : "Default (as in the file)");
    showDefaultLanguages();
  }

  // "Use defaults (Czech, English)": the languages the device gets
  // without its own, from the config's key; the list for all devices until
  // told.
  void showDefaultLanguages() {
    auto label = [this](wxCheckBox *box, const LanguageList *all, const char *key) {
      std::vector<std::string> codes = all->codes();
      if (devDefaults.type == Json::Object) {
        codes.clear();
        for (auto &c : devDefaults[key].items) codes.push_back(c.str());
      }
      wxString l;
      for (auto &c : codes) {
        wxString n = languageName(c);
        l += (l.empty() ? "" : ", ") + n.BeforeFirst(' ');
      }
      box->SetLabel(l.empty() ? wxString("Use defaults (none)") : "Use defaults (" + l + ")");
    };
    label(devUseDefaults, langs, "preferredSubtitleLanguages");
    label(devPrefDefaults, audioPref, "preferredAudioLanguages");
    label(devAvoidDefaults, audioAvoid, "avoidedAudioLanguages");
    // a longer label makes the window wider
    devicesPage->Layout();
    relayout();
  }

  void showDevice(const std::string &key) {
    devKey = key;
    askDeviceDefaults();
    DeviceSettings ds = devEdits.count(key) ? devEdits[key] : savedDevice(key);
    devUseDefaults->SetValue(!ds.ownLanguages);
    // own languages start from the defaults
    devLangs->setCodes(ds.ownLanguages ? ds.languages : langs->codes());
    devPrefDefaults->SetValue(!ds.ownPreferred);
    devAudioPref->setCodes(ds.ownPreferred ? ds.audioPreferred : audioPref->codes());
    devAvoidDefaults->SetValue(!ds.ownAvoided);
    devAudioAvoid->setCodes(ds.ownAvoided ? ds.audioAvoided : audioAvoid->codes());
    devOriginal->SetSelection(ds.original);
    devTranscode->SetSelection(ds.transcode);
    devBurnIn->SetSelection(ds.burnIn);
    devPlain->SetSelection(ds.plain);
    devLineBreak->SetSelection(ds.lineBreak);
    for (wxWindow *w : std::initializer_list<wxWindow *>{devUseDefaults, devPrefDefaults, devAvoidDefaults, devOriginal,
                                                         devTranscode, devBurnIn, devPlain, devLineBreak})
      w->Enable(!key.empty());
    devBox->Enable(!key.empty());
    devLangs->Enable2(!key.empty() && ds.ownLanguages);
    devAudioPref->Enable2(!key.empty() && ds.ownPreferred);
    devAudioAvoid->Enable2(!key.empty() && ds.ownAvoided);
    devRemove->Enable(!key.empty() && !ds.remove && devRefs.count(key) && ownProfile(devRefs[key]).second);
  }

  void deviceChanged() {
    if (devKey.empty()) return;
    DeviceSettings ds = shownDevice();
    if (ds == savedDevice(devKey)) devEdits.erase(devKey);
    else devEdits[devKey] = ds;
    changed();
  }

  // The commands making the device's settings as edited.
  void deviceCommands(const std::string &key, const DeviceSettings &e, std::vector<std::vector<wxString>> &cmds) const {
    const DeviceRef &d = devRefs.at(key);
    DeviceSettings s = savedDevice(key);
    auto own = ownProfile(d);
    std::string name = own.first;
    if (e.remove) {
      if (own.second) cmds.push_back({"config", "unset", U(("profiles.\"" + name + "\"").c_str())});
      return;
    }
    if (own.second && e.defaults()) {
      // nothing of its own left: the profile goes, unless it has more
      bool more = false;
      for (auto &m : own.second->members) {
        if (Json::sameName(m.first, "transcode")) {
          for (auto &t : m.second.members)
            more = more || (!Json::sameName(t.first, "enabled") && !Json::sameName(t.first, "burnInSubtitles"));
        } else
          more = more || (!Json::sameName(m.first, "uuid") && !Json::sameName(m.first, "ip") &&
                          !Json::sameName(m.first, "preferredSubtitleLanguages") &&
                          !Json::sameName(m.first, "preferOriginalAudio") &&
                          !Json::sameName(m.first, "preferredAudioLanguages") &&
                          !Json::sameName(m.first, "avoidedAudioLanguages") &&
                          !Json::sameName(m.first, "plainSubtitles") &&
                          !Json::sameName(m.first, "embeddedSubtitleLineBreak"));
      }
      if (!more) {
        cmds.push_back({"config", "unset", U(("profiles.\"" + name + "\"").c_str())});
        return;
      }
    }
    if (!own.second) {
      // a new profile named as the device
      std::string base = d.name.empty() ? d.address : d.name;
      base.erase(std::remove(base.begin(), base.end(), '"'), base.end());
      name = base;
      for (int i = 2; config["profiles"][name].type != Json::Null; i++) name = base + " " + std::to_string(i);
      cmds.push_back({"config", "set", U(("profiles.\"" + name + "\"." + (d.udn.empty() ? "ip" : "uuid")).c_str()),
                      U(jsonString(d.udn.empty() ? d.address : d.udn).c_str())});
    }
    wxString at = U(("profiles.\"" + name + "\".").c_str());
    auto languages = [&](const char *key, bool own, bool wasOwn, const std::vector<std::string> &l,
                         const std::vector<std::string> &was) {
      if (own == wasOwn && (!own || l == was)) return;
      if (!own) cmds.push_back({"config", "unset", at + key});
      else {
        std::string v;
        for (auto &c : l) v += (v.empty() ? "" : ", ") + jsonString(c);
        cmds.push_back({"config", "set", at + key, U(("[" + v + "]").c_str())});
      }
    };
    auto onOff = [&](const char *key, int v, int was) {
      if (v == was) return;
      if (v == 0) cmds.push_back({"config", "unset", at + key});
      else cmds.push_back({"config", "set", at + key, v == 1 ? "true" : "false"});
    };
    languages("preferredSubtitleLanguages", e.ownLanguages, s.ownLanguages, e.languages, s.languages);
    onOff("preferOriginalAudio", e.original, s.original);
    languages("preferredAudioLanguages", e.ownPreferred, s.ownPreferred, e.audioPreferred, s.audioPreferred);
    languages("avoidedAudioLanguages", e.ownAvoided, s.ownAvoided, e.audioAvoided, s.audioAvoided);
    onOff("plainSubtitles", e.plain, s.plain);
    if (e.lineBreak != s.lineBreak) {
      if (e.lineBreak == 0) cmds.push_back({"config", "unset", at + "embeddedSubtitleLineBreak"});
      else cmds.push_back({"config", "set", at + "embeddedSubtitleLineBreak", U(jsonString(lineBreakValues[e.lineBreak]).c_str())});
    }
    if (e.transcode != s.transcode) {
      if (e.transcode == 0) cmds.push_back({"config", "unset", at + "transcode.enabled"});
      else cmds.push_back({"config", "set", at + "transcode.enabled", e.transcode == 1 ? "true" : "false"});
    }
    if (e.burnIn != s.burnIn) {
      if (e.burnIn == 0) cmds.push_back({"config", "unset", at + "transcode.burnInSubtitles"});
      else cmds.push_back({"config", "set", at + "transcode.burnInSubtitles", U(jsonString(burnInValues[e.burnIn]).c_str())});
    }
  }

  // ---- the settings

  Settings current() const {
    Settings s;
    s.friendlyName = utf8(name->GetValue());
    int c = charset->GetSelection();
    s.charset = c <= 0 ? "" : utf8(charset->GetString(c));
    s.languages = langs->codes();
    s.preferOriginal = preferOriginal->GetValue();
    s.audioPreferred = audioPref->codes();
    s.audioAvoided = audioAvoid->codes();
    s.debugLog = logPage->debug->GetValue();
    for (unsigned i = 0; i < (unsigned)folders->GetItemCount(); i++)
      s.folders.emplace_back(utf8(folders->GetTextValue(i, 0)), utf8(folders->GetTextValue(i, 1)));
    s.anyNetwork = anyNet->GetValue();
    s.markLastPlayed = markLast->GetValue();
    for (unsigned i = 0; i < (unsigned)nets->GetItemCount(); i++)
      s.networks.emplace_back(utf8(nets->GetTextValue(i, 1)), utf8(nets->GetTextValue(i, 0)));
    return s;
  }

  bool listedNetwork(const std::string &router) const {
    for (unsigned i = 0; i < (unsigned)nets->GetItemCount(); i++)
      if (utf8(nets->GetTextValue(i, 1)) == router) return true;
    return false;
  }

  // Adds the networks the computer is on, named as the system shows them,
  // else by their gateways.
  void addCurrentNetworks() {
    for (auto &n : nowNets) {
      if (listedNetwork(n.router)) continue;
      wxString name = service::networkName(U(n.id.c_str()));
      if (name.empty()) name = U(n.gateway.c_str());
      if (n.openWifi) name += " (Wi-Fi without a password)";
      wxVector<wxVariant> row;
      row.push_back(wxVariant(name));
      row.push_back(wxVariant(U(n.router.c_str())));
      nets->AppendItem(row);
    }
    showNetworks();
    changed();
  }

  // The networks' controls as the check box has them; whether the
  // computer's network is allowed, as the window has it.
  void showNetworks() {
    bool on = !anyNet->GetValue();
    nets->Enable(on);
    removeNet->Enable(on && nets->GetSelectedRow() != wxNOT_FOUND);
    std::vector<wxString> missing;
    for (auto &n : nowNets)
      if (!listedNetwork(n.router)) missing.push_back(U(n.iface.c_str()));
    bool show = on && !missing.empty();
    if (show) {
      wxString say = missing.size() == 1 ? wxString("dms isn't allowed on the current network.")
                                         : "dms isn't allowed on the current networks.";
      if (netState->GetLabel() != say) netState->SetLabel(say);
    }
    if (netState->IsShown() != show || show) {
      netState->Show(show);
      addNet->Show(show);
      netState->GetParent()->Layout();
    }
  }

  // Allow: the network the computer is on added to the list; on several
  // not listed, those picked.
  void allowCurrentNetwork() {
    std::vector<const NetInfo *> missing;
    for (auto &n : nowNets)
      if (!listedNetwork(n.router)) missing.push_back(&n);
    std::vector<wxString> names;
    for (auto *n : missing) {
      wxString name = service::networkName(U(n->id.c_str()));
      names.push_back((name.empty() ? U(n->gateway.c_str()) : name) + (n->openWifi ? " (Wi-Fi without a password)" : ""));
    }
    std::vector<size_t> picked;
    if (missing.size() == 1) picked.push_back(0);
    else if (missing.size() > 1) {
      wxArrayString choices;
      wxArrayInt all;
      for (size_t i = 0; i < missing.size(); i++) {
        choices.Add(names[i] + " (" + U(missing[i]->iface.c_str()) + ")");
        all.Add(i);
      }
      wxMultiChoiceDialog d(this, "Allow dms on these networks:", "dms", choices);
      d.SetSelections(all);
      if (d.ShowModal() != wxID_OK) return;
      for (int i : d.GetSelections()) picked.push_back(i);
    }
    for (size_t i : picked) {
      wxVector<wxVariant> row;
      row.push_back(wxVariant(names[i]));
      row.push_back(wxVariant(U(missing[i]->router.c_str())));
      nets->AppendItem(row);
    }
    showNetworks();
    changed();
  }

  bool unsaved() const {
    return loaded && (current() != saved || !devEdits.empty());
  }

  void changed() {
    if (loaded) saveB->Enable(!saving && unsaved());
  }

  void showSettings(const Settings &s) {
    name->ChangeValue(U(s.friendlyName.c_str()));
    langs->setCodes(s.languages);
    preferOriginal->SetValue(s.preferOriginal);
    audioPref->setCodes(s.audioPreferred);
    audioAvoid->setCodes(s.audioAvoided);
    logPage->debug->SetValue(s.debugLog);
    int c = s.charset.empty() ? 0 : charset->FindString(U(s.charset.c_str()), true);
    if (c == wxNOT_FOUND) c = charset->Append(U(s.charset.c_str()));
    charset->SetSelection(c);
    folders->DeleteAllItems();
    for (auto &f : s.folders) {
      wxVector<wxVariant> row;
      row.push_back(wxVariant(U(f.first.c_str())));
      row.push_back(wxVariant(U(f.second.c_str())));
      folders->AppendItem(row);
    }
    anyNet->SetValue(s.anyNetwork);
    markLast->SetValue(s.markLastPlayed);
    nets->DeleteAllItems();
    for (auto &n : s.networks) {
      wxVector<wxVariant> row;
      row.push_back(wxVariant(U(n.second.c_str())));
      row.push_back(wxVariant(U(n.first.c_str())));
      nets->AppendItem(row);
    }
    showNetworks();
  }

  void load() {
    Frame *self = this;
    {
      LibResult r = readConfig();
      Json c;
      if (!r.ok || !Json::parse(r.out, c)) {
        wxMessageBox("The settings in " + configFile + " can't be read. " + firstLine(r.err), "dms",
                     wxOK | wxICON_ERROR, this);
        return;
      }
      Settings s;
      s.friendlyName = c["friendlyName"].str();
      s.charset = c["subtitleFallbackCharset"].str();
      const Json &path = c["path"], &folders = c["folders"];
      s.inPath = path.type != Json::Null;
      s.inFolders = folders.type != Json::Null;
      if (!s.inFolders && path.type == Json::String) s.folders.emplace_back(path.s, "");
      for (auto &f : folders.items) s.folders.emplace_back(f.str(), "");
      for (auto &m : folders.members) s.folders.emplace_back(m.first, m.second.str());
      // unnamed ones named as the system shows them, if the computer is
      // on them
      bool present = false;
      allowedNetworks(s.networks, present);
      s.anyNetwork = !present;
      s.markLastPlayed = c["markLastPlayed"].b;
      s.debugLog = wxString(U(c["logLevel"].str().c_str())).IsSameAs("debug", false);
      self->nowNets = currentNetworks();
      for (auto &n : s.networks)
        if (n.second.empty())
          for (auto &k : self->nowNets)
            if (k.router == n.first) n.second = utf8(service::networkName(U(k.id.c_str())));
      self->allProfile.clear();
      for (auto &p : c["profiles"].members) {
        bool all = true;
        for (auto *sel : selectors) all = all && p.second[sel].type == Json::Null;
        if (all) {
          self->allProfile = p.first;
          for (auto &l : p.second["preferredSubtitleLanguages"].items) s.languages.push_back(l.str());
          s.preferOriginal = p.second["preferOriginalAudio"].b;
          for (auto &l : p.second["preferredAudioLanguages"].items) s.audioPreferred.push_back(l.str());
          for (auto &l : p.second["avoidedAudioLanguages"].items) s.audioAvoided.push_back(l.str());
          break;
        }
      }
      self->config = c;
      self->saved = s;
      // devices with their own settings, whether or not dms has seen them
      std::vector<Json> own;
      for (auto &p : c["profiles"].members) {
        std::string uuid = p.second["uuid"].str(), ip = p.second["ip"].str();
        if (uuid.empty() && ip.empty()) continue;
        Json d;
        d.type = Json::Object;
        for (auto kv : {std::make_pair("udn", uuid), std::make_pair("address", ip), std::make_pair("profiles", p.first)}) {
          Json v;
          v.type = Json::String;
          v.s = kv.second;
          d.members.emplace_back(kv.first, v);
        }
        own.push_back(d);
      }
      self->devicesPage->setOnlyInSettings(own);
      self->showSettings(s);
      if (!wxFileExists(configFile)) {
        // a new one: served only on the network the computer is on (on
        // none, offline), till changed
        self->nowNets = currentNetworks();
        self->anyNet->SetValue(false);
        self->addCurrentNetworks();
        self->saved = self->current();
      }
      self->showDefaultLanguages();
      self->showDevice(self->devKey);
      self->loaded = true;
      self->changed();
    }
    name->SetHint(U(defaultServerName().c_str()));
  }

  // The dms config commands making the config as shown.
  std::vector<std::vector<wxString>> saveCommands(const Settings &s, const Settings &saved) const {
    std::vector<std::vector<wxString>> cmds;
    auto setOrUnset = [&](const wxString &path, const std::string &was, const std::string &value) {
      if (value == was) return;
      if (value.empty()) cmds.push_back({"config", "unset", path});
      else cmds.push_back({"config", "set", path, U(jsonString(value).c_str())});
    };
    setOrUnset("friendlyName", saved.friendlyName, s.friendlyName);
    setOrUnset("subtitleFallbackCharset", saved.charset, s.charset);
    if (s.folders != saved.folders) {
      // one folder: its content (Path); several, side by side, or named:
      // Folders, a list or folder: name
      bool named = false;
      for (auto &f : s.folders) named = named || !f.second.empty();
      std::string v;
      if (s.folderAsPath()) {
        cmds.push_back({"config", "set", "path", U(jsonString(s.folders[0].first).c_str())});
        if (saved.inFolders) cmds.push_back({"config", "unset", "folders"});
      } else if (!named) {
        for (auto &f : s.folders) v += (v.empty() ? "[" : ", ") + jsonString(f.first);
        v += "]";
      } else {
        for (auto &f : s.folders) v += (v.empty() ? "{" : ", ") + jsonString(f.first) + ": " + jsonString(f.second);
        v += "}";
      }
      if (s.folders.empty()) v = "[]"; // none shared
      if (!v.empty()) {
        cmds.push_back({"config", "set", "folders", U(v.c_str())});
        if (saved.inPath) cmds.push_back({"config", "unset", "path"});
      }
    }
    if (s.markLastPlayed != saved.markLastPlayed) {
      if (s.markLastPlayed) cmds.push_back({"config", "set", "markLastPlayed", "true"});
      else cmds.push_back({"config", "unset", "markLastPlayed"});
    }
    std::string profile = allProfile.empty() ? "All devices" : allProfile;
    auto languages = [&](const char *key, const std::vector<std::string> &l, const std::vector<std::string> &was) {
      if (l == was) return;
      wxString path = U(("profiles.\"" + profile + "\"." + key).c_str());
      if (l.empty()) cmds.push_back({"config", "unset", path});
      else {
        std::string v;
        for (auto &c : l) v += (v.empty() ? "[" : ", ") + jsonString(c);
        cmds.push_back({"config", "set", path, U((v + "]").c_str())});
      }
    };
    languages("preferredSubtitleLanguages", s.languages, saved.languages);
    if (s.preferOriginal != saved.preferOriginal) {
      wxString path = U(("profiles.\"" + profile + "\".preferOriginalAudio").c_str());
      if (s.preferOriginal) cmds.push_back({"config", "set", path, "true"});
      else cmds.push_back({"config", "unset", path});
    }
    languages("preferredAudioLanguages", s.audioPreferred, saved.audioPreferred);
    languages("avoidedAudioLanguages", s.audioAvoided, saved.audioAvoided);
    if (s.debugLog != saved.debugLog) {
      if (s.debugLog) cmds.push_back({"config", "set", "logLevel", "\"debug\""});
      else cmds.push_back({"config", "unset", "logLevel"});
    }
    // on any network: the list kept, commented out
    if (s.anyNetwork != saved.anyNetwork || s.networks != saved.networks)
      cmds.push_back(networksCommand(s.networks, !s.anyNetwork));
    for (auto &e : devEdits) deviceCommands(e.first, e.second, cmds);
    return cmds;
  }

  // The changes to make a new config of the settings: all but the
  // defaults, no folder shared yet, dms's data beside it.
  std::vector<std::vector<wxString>> newConfigCommands(const Settings &s) const {
    auto cmds = saveCommands(s, Settings());
    if (s.folders.empty()) cmds.push_back({"config", "set", "folders", "[]"});
    cmds.push_back({"config", "set", "dataPath", "\".\""});
    return cmds;
  }

  // The command setting the allowed networks (router, name), commented
  // out unless on.
  static std::vector<wxString> networksCommand(const std::vector<std::pair<std::string, std::string>> &networks,
                                               bool on) {
    std::string v;
    for (auto &n : networks)
      v += (v.empty() ? "" : ", ") + ("{\"MAC\": " + jsonString(n.first) + ", \"Name\": " + jsonString(n.second) + "}");
    return {"config", "networks", "allowedNetworks", U(("[" + v + "]").c_str()), on ? "true" : "false"};
  }

  // The commands' changes, as the library takes them: a JSON list.
  static std::string changesOf(const std::vector<std::vector<wxString>> &cmds) {
    std::string changes;
    for (auto &c : cmds) {
      changes += changes.empty() ? "[" : ", ";
      changes += "{\"path\": " + jsonString(utf8(c[2]));
      if (c[1] == "set") changes += ", \"value\": " + utf8(c[3]);
      if (c[1] == "networks") changes += ", \"networks\": " + utf8(c[3]) + ", \"on\": " + utf8(c[4]);
      changes += "}";
    }
    return changes + "]";
  }

  // Saves the settings; false: not saved.
  bool save() {
    bool fresh = !wxFileExists(configFile);
    auto cmds = fresh ? newConfigCommands(current()) : saveCommands(current(), saved);
    if (!cmds.empty()) {
      LibResult r = applyToConfig(changesOf(cmds));
      if (!r.ok) {
        closeAfterSave = false;
        wxMessageBox("The settings couldn't be saved. " + firstLine(r.err), "dms", wxOK | wxICON_ERROR, this);
        changed();
        return false;
      }
    }
    Settings was = saved;
    saved = current();
    saved.inPath = was.inPath;
    saved.inFolders = was.inFolders;
    if (fresh || saved.folders != was.folders) {
      saved.inPath = saved.folderAsPath();
      saved.inFolders = !saved.inPath;
    }
    devEdits.clear();
    changed();
    if (closeAfterSave) {
      Destroy();
      return true;
    }
    load(); // as dms reads it now
    if (running()) {
      restartBar->Show();
      relayout();
    }
    return true;
  }

public:
  Frame() : wxFrame(nullptr, wxID_ANY, "dms", wxDefaultPosition, wxSize(700, 620)) {
    SetIcons(appIcons());
    root = new wxPanel(this);
    auto *rs = new wxBoxSizer(wxVERTICAL);

    auto *svc = new wxBoxSizer(wxHORIZONTAL);
    state = new wxStaticText(root, wxID_ANY, "");
    light = new wxStaticBitmap(root, wxID_ANY, dot(state->GetCharHeight(), grey, GetContentScaleFactor()));
#ifdef __WXMSW__
    // a pixel higher: centred on the text's letters, not its line
    svc->Add(light, 0, wxALIGN_CENTER_VERTICAL | wxBOTTOM, 2);
    svc->AddSpacer(4);
#else
    // a pixel lower, there
    svc->Add(light, 0, wxALIGN_CENTER_VERTICAL | wxTOP, 2);
    svc->AddSpacer(4);
#endif
    svc->Add(state, 1, wxALIGN_CENTER_VERTICAL);
    startStopB = button(root, "Start");
    restartB = button(root, "Restart");
    installB = button(root, "Uninstall"); // the longer label sizes it
    for (auto *b : {startStopB, restartB, installB}) svc->Add(b, 0, wxLEFT, 6);
    rs->Add(svc, 0, wxEXPAND | wxALL, 8);
    startStopB->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { control(running() ? "stop" : "start"); });
    restartB->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { control("restart"); });
    installB->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      if (!installed()) {
        install();
        return;
      }
      wxRichMessageDialog d(this, "Remove the dms service? Devices will no longer see dms.", "dms",
                            wxYES_NO | wxNO_DEFAULT | wxICON_QUESTION);
#ifdef __WXMSW__
      if (fw.allowed) d.ShowCheckBox("Remove its firewall rule too", true);
#endif
      d.SetYesNoLabels("Remove", "Cancel"); // as the rest, not as Windows' language has them
      if (d.ShowModal() != wxID_YES) return;
      serviceAction(d.IsCheckBoxChecked() ? "uninstall+firewall" : "uninstall");
    });
    fwRow = new wxBoxSizer(wxHORIZONTAL);
    fwState = new wxStaticText(root, wxID_ANY, "");
    fwB = button(root, "Allow access"); // the longer label sizes it
    fwRow->Add(fwState, 1, wxALIGN_CENTER_VERTICAL);
    fwRow->Add(fwB);
    // the button hidden (Linux): the row as high still; not by reserving the
    // button's space, which would keep the hidden row's
    fwRow->SetMinSize(wxSize(-1, fwB->GetBestSize().y));
    rs->Add(fwRow, 0, wxEXPAND | wxLEFT | wxRIGHT | wxBOTTOM, 8);
    fwB->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { firewallDialog(); });
#ifndef __WXMSW__
    rs->Show(fwRow, false); // until firewalld is found running
#endif

    restartBar = new wxPanel(root);
    auto *rb = new wxBoxSizer(wxHORIZONTAL);
    rb->Add(new wxStaticText(restartBar, wxID_ANY, "Saved. The changes apply when dms restarts; playing stops then."),
            1, wxALIGN_CENTER_VERTICAL);
    restartNow = button(restartBar, "Restart now");
    rb->Add(restartNow);
    restartBar->SetSizer(rb);
    restartBar->Hide();
    restartNow->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { control("restart"); });

#ifdef __WXMSW__
    // tabs as wide as each other (set when they're all there), the other
    // tabs as high as the buttons, the current one (always) 2 pixels higher
    nb = new wxNotebook(root, wxID_ANY, wxDefaultPosition, wxDefaultSize, wxNB_FIXEDWIDTH);
#else
    nb = new wxNotebook(root, wxID_ANY);
#endif
    rs->Add(nb, 1, wxEXPAND);
    const wxString langTip = "Offered first, in this order: some TVs show only the first subtitles.\n"
                             "In videos, the first is turned on, unless it is in the language of the audio.";
    const wxString originalTip = "In videos with several audio tracks, the original one is played:\n"
                                 "as the video marks it, or names it (\"English [Original]\").";
    const wxString prefAudioTip = "In videos with several audio tracks, these languages are played next\n"
                                  "(after the original, if preferred), in this order: to get dubbing, say.";
    const wxString avoidAudioTip = "In videos with several audio tracks, these languages are played last:\n"
                                   "those videos often have them dubbed.";
    const wxString burnTip = "Drawn into a converted video, subtitles are always shown.\n"
                             "Image only: Blu-ray and DVD subtitles (pictures, which devices can't take\n"
                             "as files), when there are no text ones in a preferred language.\n"
                             "All: any, for devices that show no subtitle files.";

    // Sharing
    auto *share = new wxPanel(nb);
    auto *s = new wxBoxSizer(wxVERTICAL);
    auto *g = new wxFlexGridSizer(2, 8, 8);
    g->AddGrowableCol(1);
    name = textField(share);
    field(share, g, "Server name:", name, "");
    wxString charsets[] = {"(none)", "windows-1250", "iso-8859-2", "windows-1252", "iso-8859-1", "windows-1251"};
    charset = new Choice(share, WXSIZEOF(charsets), charsets);
    charset->SetSelection(0);
    field(share, g, "Fallback subtitle charset:", charset,
          "For subtitle files neither UTF-8 nor UTF-16,\nsuch as older Czech ones (windows-1250).");
    s->Add(g, 0, wxEXPAND | wxALL, 10);

    // the languages side by side, each named over it
    // the columns as wide as each other
    auto *lr = new wxGridSizer(1, 3, 0, 12);
    auto column = [share, lr](const wxString &label, const wxString &tip) {
      auto *c = new wxBoxSizer(wxVERTICAL);
      auto *l = new wxStaticText(share, wxID_ANY, label);
      l->SetToolTip(tip);
      c->Add(l, 0, wxBOTTOM, 4);
      auto *list = new LanguageList(share, true);
      list->SetToolTip(tip);
      c->Add(list, 1, wxEXPAND);
      lr->Add(c, 1, wxEXPAND);
      return list;
    };
    langs = column("Preferred subtitle languages:", langTip);
    audioPref = column("Preferred audio languages:", prefAudioTip);
    audioAvoid = column("Avoided audio languages:", avoidAudioTip);
    s->Add(lr, 0, wxEXPAND | wxLEFT | wxRIGHT, 10);
    preferOriginal = new wxCheckBox(share, wxID_ANY, "Prefer the original audio");
    preferOriginal->SetToolTip(originalTip);
    s->Add(preferOriginal, 0, wxALL, 10);

    s->Add(new wxStaticText(share, wxID_ANY, "Folders:"), 0, wxLEFT | wxRIGHT, 10);
    auto *fs = new wxBoxSizer(wxHORIZONTAL);
    folders = table(share);
    folders->AppendTextColumn("Folder", wxDATAVIEW_CELL_INERT, 280);
    folders->AppendTextColumn("Display name", wxDATAVIEW_CELL_EDITABLE, 180);
    folders->SetToolTip("Devices show the display name, else the folder's.\n"
                        "Double-click to change it.");
    fs->Add(folders, 1, wxEXPAND | wxALL, edge(share));
    auto *fb = new wxBoxSizer(wxVERTICAL);
    auto *addF = button(share, "Add...");
    auto *renameF = button(share, "Rename");
    auto *removeF = button(share, "Remove");
    fb->Add(addF, 0, wxEXPAND);
    fb->Add(renameF, 0, wxEXPAND | wxTOP, 4);
    fb->Add(removeF, 0, wxEXPAND | wxTOP, 4);
    fs->Add(fb, 0, wxLEFT, 8 - edge(share));
    // no arrows (devices sort the folders by name), their room kept: the
    // buttons a column with those beside the languages
    auto *arrow = arrowButton(share, true);
    int arrows = 4 + std::max(arrow->GetBestSize().x, arrow->GetMinSize().x);
    arrow->Destroy();
    fs->AddSpacer(arrows);
    sideButtons = {addF, renameF, removeF};
    s->Add(fs, 1, wxEXPAND | wxLEFT | wxRIGHT | wxTOP, 10);
    markLast = new wxCheckBox(share, wxID_ANY, "Show what was played last");
    markLast->SetToolTip(U("Devices show \"03 (\u25B6) The War\", and \"(\u25B6) Season 1\" first."));
    markLast->Bind(wxEVT_CHECKBOX, [this](wxCommandEvent &) { changed(); });
    s->Add(markLast, 0, wxLEFT | wxRIGHT | wxTOP, 10);

    // the networks served on: a laptop at home, not in a café
    // its heading's line saying whether the computer's network is
    // allowed, with Allow: their place kept when hidden, the window not
    // growing for them; over the list only, Allow ending at its border
    auto *nh = new wxBoxSizer(wxHORIZONTAL);
    nh->Add(new wxStaticText(share, wxID_ANY, "Allowed networks:"), 0, wxALIGN_CENTER_VERTICAL);
    nh->AddStretchSpacer();
    netState = new wxStaticText(share, wxID_ANY, "dms isn't allowed on the current network.");
    netState->SetForegroundColour(*wxRED);
    nh->Add(netState, 0, wxALIGN_CENTER_VERTICAL | wxRESERVE_SPACE_EVEN_IF_HIDDEN);
    addNet = button(share, "Allow");
    nh->Add(addNet, 0, wxLEFT | wxRESERVE_SPACE_EVEN_IF_HIDDEN, 8);
    auto *ns = new wxBoxSizer(wxHORIZONTAL);
    auto *nl = new wxBoxSizer(wxVERTICAL);
    nl->Add(nh, 0, wxEXPAND | wxLEFT | wxRIGHT, edge(share));
    nl->AddSpacer(10);
    nets = table(share, wxDV_SINGLE, wxSize(-1, -1));
    nets->AppendTextColumn("Network", wxDATAVIEW_CELL_EDITABLE, 280);
    nets->AppendTextColumn("Told by", wxDATAVIEW_CELL_INERT, 180);
    nets->SetToolTip("dms serves only on these networks: a Wi-Fi with a password by its name,\n"
                     "others by their routers; on ones without a router (VPNs) too.\n"
                     "Double-click to rename.");
    nets->SetMinSize(wxSize(-1, nets->GetCharHeight() * 2 + 3 * (nets->GetCharHeight() + nets->FromDIP(8))));
    nl->Add(nets, 1, wxEXPAND | wxALL, edge(share));
    ns->Add(nl, 1, wxEXPAND);
    removeNet = button(share, "Remove");
    auto *nb2 = new wxBoxSizer(wxVERTICAL);
    nb2->AddSpacer(nh->CalcMin().y + 10); // level with the list
    nb2->Add(removeNet, 0, wxEXPAND);
    ns->Add(nb2, 0, wxLEFT, 8 - edge(share));
    ns->AddSpacer(arrows); // the buttons a column, as above
    s->Add(ns, 0, wxEXPAND | wxLEFT | wxRIGHT | wxTOP, 10);
    anyNet = new wxCheckBox(share, wxID_ANY, "Serve on any network");
    s->Add(anyNet, 0, wxALL, 10);
    sideButtons.push_back(removeNet);
    share->SetSizer(s);
    addNet->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { allowCurrentNetwork(); });
    anyNet->Bind(wxEVT_CHECKBOX, [this](wxCommandEvent &) {
      // only on those listed again: the network the computer is on, at
      // once, else dms would stop serving there too
      if (!anyNet->GetValue() && nets->GetItemCount() == 0) addCurrentNetworks();
      showNetworks();
      changed();
    });
    auto removeNetwork = [this] {
      int row = nets->GetSelectedRow();
      if (row == wxNOT_FOUND || anyNet->GetValue()) return;
      nets->DeleteItem(row);
      showNetworks();
      changed();
    };
    removeNet->Bind(wxEVT_BUTTON, [removeNetwork](wxCommandEvent &) { removeNetwork(); });
    nets->Bind(wxEVT_DATAVIEW_SELECTION_CHANGED, [this](wxDataViewEvent &) { showNetworks(); });
    nets->Bind(wxEVT_DATAVIEW_ITEM_VALUE_CHANGED, [this](wxDataViewEvent &) { changed(); });
    share->Bind(wxEVT_CHAR_HOOK, [this, removeNetwork](wxKeyEvent &e) {
      wxWindow *f = wxWindow::FindFocus();
      if (e.GetKeyCode() == WXK_DELETE && f && (f == nets || f->GetParent() == nets)) removeNetwork();
      else e.Skip();
    });
    nets->Bind(wxEVT_DATAVIEW_ITEM_CONTEXT_MENU, [this, removeNetwork](wxDataViewEvent &e) {
      if (!e.GetItem().IsOk() || anyNet->GetValue()) return;
      nets->Select(e.GetItem());
      showNetworks();
      wxMenu menu;
      menu.Append(wxID_DELETE, "Remove\tDel");
      if (nets->GetPopupMenuSelectionFromUser(menu) == wxID_DELETE) removeNetwork();
    });
    nb->AddPage(share, "Sharing");

    addF->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      wxDirDialog d(this, "Folders to share", "", wxDD_DEFAULT_STYLE | wxDD_DIR_MUST_EXIST | wxDD_MULTIPLE);
      if (d.ShowModal() != wxID_OK) return;
      wxArrayString paths;
      d.GetPaths(paths);
      for (auto &p : paths) {
        wxVector<wxVariant> row;
        row.push_back(wxVariant(p));
        row.push_back(wxVariant(wxString()));
        folders->AppendItem(row);
      }
      changed();
    });
    renameF->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      int row = folders->GetSelectedRow();
      if (row != wxNOT_FOUND) folders->EditItem(folders->RowToItem(row), folders->GetColumn(1));
    });
    removeF->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      int row = folders->GetSelectedRow();
      if (row == wxNOT_FOUND) return;
      folders->DeleteItem(row);
      changed();
    });
    folders->Bind(wxEVT_DATAVIEW_ITEM_VALUE_CHANGED, [this](wxDataViewEvent &) { changed(); });
    name->Bind(wxEVT_TEXT, [this](wxCommandEvent &) { changed(); });
    charset->Bind(wxEVT_CHOICE, [this](wxCommandEvent &) { changed(); });
    langs->onChange = [this] {
      showDefaultLanguages();
      changed();
    };
    audioPref->onChange = langs->onChange;
    audioAvoid->onChange = langs->onChange;
    preferOriginal->Bind(wxEVT_CHECKBOX, [this](wxCommandEvent &) {
      if (devDefaults.type != Json::Object) devOriginal->SetString(0, preferOriginal->GetValue() ? "Default (on)" : "Default (off)");
      changed();
    });

    // Devices
    devicesPage = new DevicesPage(nb, [&](wxStaticBoxSizer *box) {
      devBox = box->GetStaticBox();
      auto *bp = devBox;
      // the languages side by side, each named over it; the choices
      // below, two to a row
      // the columns as wide as each other
      auto *lr = new wxGridSizer(1, 3, 0, 12);
      auto *cg = new wxFlexGridSizer(4, 8, 8);
      cg->AddGrowableCol(1);
      cg->AddGrowableCol(3);
      // a list of languages with "Use defaults" over it
      auto ownList = [this, bp, lr](const wxString &label, const wxString &tip, wxCheckBox *&useDefaults,
                                    LanguageList *&list) {
        auto *c = new wxBoxSizer(wxVERTICAL);
        auto *l = new wxStaticText(bp, wxID_ANY, label);
        wxString t = tip + "\nFor this device, unless the defaults are used.";
        l->SetToolTip(t);
        c->Add(l, 0, wxBOTTOM, 4);
        useDefaults = new wxCheckBox(bp, wxID_ANY, "Use defaults");
        useDefaults->SetValue(true);
        useDefaults->SetToolTip(t);
        list = new LanguageList(bp, true);
        list->Enable2(false);
        LanguageList *ll = list;
        useDefaults->Bind(wxEVT_CHECKBOX, [this, ll](wxCommandEvent &e) {
          ll->Enable2(!e.IsChecked());
          deviceChanged();
        });
        list->onChange = [this] { deviceChanged(); };
        c->Add(useDefaults);
        c->Add(list, 1, wxEXPAND | wxTOP, 4);
        lr->Add(c, 1, wxEXPAND);
      };
      ownList("Preferred subtitle languages:", langTip, devUseDefaults, devLangs);
      ownList("Preferred audio languages:", prefAudioTip, devPrefDefaults, devAudioPref);
      ownList("Avoided audio languages:", avoidAudioTip, devAvoidDefaults, devAudioAvoid);
      wxString onOff[] = {"Default (on)", "On", "Off"};
      devOriginal = new Choice(bp, 3, onOff);
      devOriginal->SetSelection(0);
      field(bp, cg, "Prefer the original audio:", devOriginal,
            originalTip + "\nDefault: by the settings for all devices.");
      devTranscode = new Choice(bp, 3, onOff);
      devTranscode->SetSelection(0);
      field(bp, cg, "Transcode unsupported formats:", devTranscode,
            "Videos it can't play are converted while playing.\n"
            "Default: by its profile and the settings for all devices.");
      wxString burn[] = {"Default (image only)", "Image only", "All", "None"};
      devBurnIn = new Choice(bp, 4, burn);
      devBurnIn->SetSelection(0);
      field(bp, cg, "Burn in subtitles when transcoding:", devBurnIn,
            burnTip + "\nDefault: by its profile and the settings for all devices.");
      devPlain = new Choice(bp, 3, onOff);
      devPlain->SetSelection(0);
      field(bp, cg, "Plain subtitles:", devPlain,
            "Subtitles without their markup (<i>, <font ...>, {\\an8}), for TVs that show it as text.\n"
            "Default: by its profile and the settings for all devices.");
      wxString breaks[] = {"Default (as in the file)", "As in the file", "CR", "LF"};
      devLineBreak = new Choice(bp, 4, breaks);
      devLineBreak->SetSelection(0);
      field(bp, cg, "Subtitle line breaks in videos:", devLineBreak,
            "For TVs that break the lines of subtitles in a video only at one of them,\n"
            "joining them otherwise (some Samsung TVs: CR).\n"
            "Default: by its profile and the settings for all devices.");
      box->Add(lr, 0, wxEXPAND | wxALL, 8);
      box->Add(cg, 0, wxEXPAND | wxLEFT | wxRIGHT | wxBOTTOM, 8);
      devRemove = button(bp, "Remove settings");
      box->Add(devRemove, 0, wxALIGN_RIGHT | wxRIGHT | wxBOTTOM, 8);
      devRemove->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
        DeviceSettings ds;
        ds.remove = true;
        devEdits[devKey] = ds;
        showDevice(devKey);
        changed();
      });
      for (wxChoice *c : {devOriginal, devTranscode, devBurnIn, devPlain, devLineBreak})
        c->Bind(wxEVT_CHOICE, [this](wxCommandEvent &) { deviceChanged(); });
    });
    devicesPage->onSelect = [this](const Json *d) {
      std::string key;
      if (d) {
        key = DevicesPage::key(*d);
        devRefs[key] = {(*d)["udn"].str(), (*d)["address"].str(), utf8(DevicesPage::name(*d))};
      }
      showDevice(key);
    };
    showDevice("");
    nb->AddPage(devicesPage, "Devices");

    logPage = new LogPage(nb);
    logPage->debug->Bind(wxEVT_CHECKBOX, [this](wxCommandEvent &) { changed(); });
    nb->AddPage(logPage, "Log");
#ifdef __WXMSW__
    {
      // all as wide as the widest, labels in the middle
      int widest = 0;
      for (size_t i = 0; i < nb->GetPageCount(); i++) widest = std::max(widest, nb->GetTextExtent(nb->GetPageText(i)).x);
      nb->SetTabSize(wxSize(widest + FromDIP(2 * 12), FromDIP(23)));
    }
#endif

    // saved, to restart: on Save's line, always there (the window not
    // growing for it)
    auto *bottom = new wxBoxSizer(wxHORIZONTAL);
    bottom->Add(restartBar, 1, wxALIGN_CENTER_VERTICAL | wxRIGHT | wxRESERVE_SPACE_EVEN_IF_HIDDEN, 6);
    saveB = button(root, "Save");
    saveB->Disable();
    bottom->Add(saveB);
    rs->Add(bottom, 0, wxEXPAND | wxALL, 8);
    saveB->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) { save(); });
    root->SetSizer(rs);
    {
      // the buttons beside the lists alike wide: a column
      int w = 0;
      for (auto *b : sideButtons) w = std::max({w, b->GetBestSize().x, b->GetMinSize().x});
      for (auto *b : sideButtons) b->SetMinSize(wxSize(w, b->GetMinSize().y));
    }
    {
      // the service bar's buttons and the firewall's alike wide: a column
      std::vector<wxButton *> bar{startStopB, restartB, installB, fwB, restartNow};
      int w = 0;
      for (auto *b : bar) w = std::max({w, b->GetBestSize().x, b->GetMinSize().x});
      for (auto *b : bar) b->SetMinSize(wxSize(w, b->GetMinSize().y));
    }
    {
      // at least as big as all it holds (the largest page's settings)
      wxSize best = root->GetBestSize(), now = GetClientSize();
      SetClientSize(wxSize(std::max(now.x, best.x), std::max(now.y, best.y)));
      SetMinClientSize(best);
    }

#ifdef __WXQT__
    // once shown: the tabs' frame is measured then
    CallAfter([this] { relayout(); });
#endif
    if (const char *t = getenv("DMS_GUI_TAB")) nb->SetSelection(atoi(t)); // for screenshots
    nb->Bind(wxEVT_NOTEBOOK_PAGE_CHANGED, [this](wxBookCtrlEvent &e) {
      e.Skip();
      CallAfter([this] { maybeRefresh(); });
    });
    // every second: the shown page, if due; the service's state every 10
    ticker.Bind(wxEVT_TIMER, [this](wxTimerEvent &) {
      maybeRefresh();
      if (++ticks % 10 == 0 && !busy && IsShown() && !IsIconized()) askStatus();
    });
    ticker.Start(1000);

    Bind(wxEVT_CLOSE_WINDOW, [this](wxCloseEvent &e) {
      if (!e.CanVeto() || !unsaved()) {
        e.Skip();
        return;
      }
      wxMessageDialog d(this, "Save the changes to the settings?", "dms",
                        wxYES_NO | wxCANCEL | wxYES_DEFAULT | wxICON_QUESTION);
      d.SetYesNoCancelLabels("Save", "Discard", "Cancel");
      switch (d.ShowModal()) {
      case wxID_YES:
        e.Veto();
        closeAfterSave = true;
        save();
        break;
      case wxID_NO: e.Skip(); break;
      default: e.Veto();
      }
    });

    showStatus();
    askStatus();
    load();
    CallAfter([this] { maybeRefresh(); });
  }
};

class App : public wxApp {
public:
  bool OnInit() override {
    wxImage::AddHandler(new wxPNGHandler);
    SetAppName("dms"); // the window's class: the .desktop file's StartupWMClass
#ifndef __WXMSW__
    desktopEntry();
#endif
#ifdef __WXMSW__
    if (argc > 2 && wxString(argv[1]) == "--service") ExitProcess(service::elevated(argc, argv));
#endif
    configFile = configArg(argc, argv);
    configGiven = !configFile.empty();
    configFile = chooseConfig();
    (new Frame())->Show();
    return true;
  }
};

#ifdef DMS_GUI_MODULE
wxIMPLEMENT_APP_NO_MAIN(App);
extern "C" __attribute__((visibility("default"))) int dms_gui_main(int argc, char **argv) {
  return wxEntry(argc, argv);
}
#else
wxIMPLEMENT_APP(App);
#endif
