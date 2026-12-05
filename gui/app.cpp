// dms settings: a window of native controls (wxWidgets) that reads and
// changes dms through its commands (dms config, dms service).
#include <wx/wx.h>
#include <wx/notebook.h>
#include <wx/listctrl.h>
#include <wx/dataview.h>
#include <wx/choicdlg.h>
#include <wx/artprov.h>
#include <wx/bmpbuttn.h>
#include <wx/fontenum.h>
#include <wx/process.h>
#include <wx/stdpaths.h>
#include <wx/filename.h>
#include <wx/weakref.h>
#include <ctime>
#include <functional>

#include "json.h"

#define U(s) wxString::FromUTF8(s)

// Languages to pick from, by ISO 639-2 code: dms takes these.
static const char *languages[][2] = {
  {"cze", "Czech"}, {"slo", "Slovak"}, {"eng", "English"}, {"ger", "German"},
  {"fre", "French"}, {"spa", "Spanish"}, {"ita", "Italian"}, {"pol", "Polish"},
  {"hun", "Hungarian"}, {"rus", "Russian"}, {"ukr", "Ukrainian"}, {"por", "Portuguese"},
  {"dut", "Dutch"}, {"swe", "Swedish"}, {"nor", "Norwegian"}, {"dan", "Danish"},
  {"fin", "Finnish"}, {"jpn", "Japanese"}, {"chi", "Chinese"}, {"kor", "Korean"},
};

static wxString languageName(const wxString &code) {
  for (auto &l : languages)
    if (code == l[0]) return wxString(l[1]) + " (" + code + ")";
  return code;
}

// A list of languages in order: add from the list, remove, move up and down
// (arrows from the theme). Buttons beside it (tall windows) or below it.
class LanguageList : public wxPanel {
  wxListBox *list;
  wxButton *add, *remove, *up, *down;

  // An arrow button: on Windows a glyph of its icon font (Segoe Fluent
  // Icons on 11, Segoe MDL2 Assets on 10), else a plain arrow; elsewhere
  // the theme's icon.
  wxButton *arrow(bool isUp) {
#ifdef __WXMSW__
    for (const char *face : {"Segoe Fluent Icons", "Segoe MDL2 Assets"}) {
      if (wxFontEnumerator::IsValidFacename(face)) {
        auto *b = new wxButton(this, wxID_ANY, wxString(wxUniChar(isUp ? 0xE70E : 0xE70D)), wxDefaultPosition,
                               wxDefaultSize, wxBU_EXACTFIT);
        b->SetFont(wxFont(wxFontInfo(9).FaceName(face)));
        return b;
      }
    }
    return new wxButton(this, wxID_ANY, U(isUp ? "▲" : "▼"), wxDefaultPosition, wxDefaultSize, wxBU_EXACTFIT);
#else
    // a push button with the icon, framed as buttons are (an icon-only
    // bitmap button may be drawn flat)
    auto *b = new wxButton(this, wxID_ANY, "", wxDefaultPosition, wxDefaultSize, wxBU_EXACTFIT);
    b->SetBitmap(wxArtProvider::GetBitmapBundle(isUp ? wxART_GO_UP : wxART_GO_DOWN, wxART_BUTTON));
    return b;
#endif
  }

public:
  LanguageList(wxWindow *parent, std::initializer_list<const char *> codes, bool below = false) : wxPanel(parent) {
    list = new wxListBox(this, wxID_ANY);
    for (auto c : codes) list->Append(languageName(c));
    add = new wxButton(this, wxID_ANY, "Add...");
    remove = new wxButton(this, wxID_ANY, "Remove");
    up = arrow(true);
    down = arrow(false);
    up->SetToolTip("Move up");
    down->SetToolTip("Move down");
    auto *arrows = new wxBoxSizer(wxVERTICAL);
    arrows->Add(up);
    arrows->Add(down, 0, wxTOP, 4);
    auto *top = new wxBoxSizer(wxHORIZONTAL);
    top->Add(list, 1, wxEXPAND);
    if (below) {
      top->Add(arrows, 0, wxLEFT, 6);
      list->SetMinSize(wxSize(-1, arrows->CalcMin().y + 20));
      auto *s = new wxBoxSizer(wxVERTICAL);
      s->Add(top, 1, wxEXPAND);
      auto *b = new wxBoxSizer(wxHORIZONTAL);
      b->Add(add);
      b->Add(remove, 0, wxLEFT, 6);
      s->Add(b, 0, wxTOP, 6);
      SetSizer(s);
    } else {
      auto *b = new wxBoxSizer(wxVERTICAL);
      b->Add(add, 0, wxEXPAND);
      b->Add(remove, 0, wxEXPAND | wxTOP, 4);
      top->Add(b, 0, wxLEFT, 8);
      top->Add(arrows, 0, wxLEFT, 4);
      SetSizer(top);
      // as high as the buttons beside it; it scrolls with more languages
      list->SetMinSize(wxSize(-1, b->CalcMin().y));
    }
    add->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      wxArrayString names;
      for (auto &l : languages) names.Add(languageName(l[0]));
      wxSingleChoiceDialog d(this, "Language:", "Add a subtitle language", names);
      if (d.ShowModal() == wxID_OK && list->FindString(d.GetStringSelection()) == wxNOT_FOUND)
        list->Append(d.GetStringSelection());
    });
    remove->Bind(wxEVT_BUTTON, [this](wxCommandEvent &) {
      if (list->GetSelection() != wxNOT_FOUND) list->Delete(list->GetSelection());
    });
    auto move = [this](int by) {
      int i = list->GetSelection(), j = i + by;
      if (i == wxNOT_FOUND || j < 0 || j >= (int)list->GetCount()) return;
      wxString s = list->GetString(i);
      list->Delete(i);
      list->Insert(s, j);
      list->SetSelection(j);
    };
    up->Bind(wxEVT_BUTTON, [move](wxCommandEvent &) { move(-1); });
    down->Bind(wxEVT_BUTTON, [move](wxCommandEvent &) { move(1); });
  }
  void Enable2(bool on) {
    for (wxWindow *w : std::initializer_list<wxWindow *>{list, add, remove, up, down}) w->Enable(on);
  }
};

// dms, beside this program.
static wxString dmsPath() {
  wxFileName f(wxStandardPaths::Get().GetExecutablePath());
#ifdef __WXMSW__
  f.SetFullName("dms.exe");
#else
  f.SetFullName("dms");
#endif
  return f.GetFullPath();
}

// A dms command run in the background: its output and error read as they
// come (a full pipe would stop it), done called with its exit code and
// them, as UTF-8.
class DmsCommand : public wxProcess {
  std::function<void(int, const std::string &, const std::string &)> done;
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

public:
  DmsCommand(std::function<void(int, const std::string &, const std::string &)> done) : done(std::move(done)) {
    Redirect();
    reader.Bind(wxEVT_TIMER, [this](wxTimerEvent &) {
      drain(GetInputStream(), out);
      drain(GetErrorStream(), err);
    });
    reader.Start(50);
  }
  void OnTerminate(int, int status) override {
    reader.Stop();
    drain(GetInputStream(), out);
    drain(GetErrorStream(), err);
    done(status, out, err);
    delete this;
  }

  // Runs dms with the arguments; false when it couldn't be started.
  static bool run(const wxArrayString &args, std::function<void(int, const std::string &, const std::string &)> done) {
    wxString cmd = "\"" + dmsPath() + "\"";
    for (auto &a : args) cmd += " \"" + a + "\"";
    auto *p = new DmsCommand(std::move(done));
    if (wxExecute(cmd, wxEXEC_ASYNC | wxEXEC_HIDE_CONSOLE, p) == 0) {
      p->reader.Stop();
      delete p;
      return false;
    }
    return true;
  }
};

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

// When a device last connected, for the list: Now (in the last two
// minutes: playing or browsing), a time today, Yesterday and a time, a
// date and a time; Never.
static wxString lastConnected(const std::string &rfc3339) {
  time_t t = parseTime(rfc3339);
  if (t == 0) return "Never";
  if (time(nullptr) - t < 120) return "Now";
  wxDateTime when(t), today = wxDateTime::Today();
  if (when >= today) return when.Format("%H:%M");
  if (when >= today - wxDateSpan::Day()) return "Yesterday " + when.Format("%H:%M");
  return when.FormatDate() + " " + when.Format("%H:%M");
}

// The devices dms has seen (dms service devices), asked again while the
// page is shown, at most every 30 seconds.
class DevicesPage : public wxPanel {
  wxListCtrl *list;
  wxStaticBoxSizer *box;
  wxStaticText *message;
  std::vector<Json> devices;
  wxLongLong asked = 0; // ms
  bool asking = false;

  static std::string key(const Json &d) { return d["udn"].str().empty() ? d["address"].str() : d["udn"].str(); }
  static wxString name(const Json &d) {
    std::string n = d["name"].str();
    return U(n.empty() ? d["userAgent"].str().c_str() : n.c_str());
  }

  void show(const std::string &out, const std::string &err, int status) {
    Json all;
    if (status != 0 || !Json::parse(out, all) || all.type != Json::Array) {
      wxString e = U(err.c_str()).Trim();
      message->SetLabel(e.empty() ? wxString("dms didn't tell the devices.") : e);
      message->Show();
      Layout();
      return;
    }
    message->Hide();
    std::string selected;
    long sel = list->GetNextItem(-1, wxLIST_NEXT_ALL, wxLIST_STATE_SELECTED);
    if (sel >= 0 && sel < (long)devices.size()) selected = key(devices[sel]);
    devices = all.items;
    list->Freeze();
    list->DeleteAllItems();
    for (size_t i = 0; i < devices.size(); i++) {
      const Json &d = devices[i];
      long row = list->InsertItem(i, name(d));
      list->SetItem(row, 1, U(d["model"].str().c_str()));
      list->SetItem(row, 2, U(d["address"].str().c_str()));
      list->SetItem(row, 3, U(d["profiles"].str().c_str()));
      list->SetItem(row, 4, lastConnected(d["connected"].str()));
      if (key(d) == selected) list->SetItemState(row, wxLIST_STATE_SELECTED, wxLIST_STATE_SELECTED);
    }
    list->Thaw();
    if (wxFrame *f = wxDynamicCast(wxGetTopLevelParent(this), wxFrame))
      f->SetStatusText(wxString::Format(devices.size() == 1 ? "%zu device seen" : "%zu devices seen", devices.size()));
    selectionChanged();
  }

  void selectionChanged() {
    long sel = list->GetNextItem(-1, wxLIST_NEXT_ALL, wxLIST_STATE_SELECTED);
    box->GetStaticBox()->SetLabel(sel >= 0 && sel < (long)devices.size() ? name(devices[sel]) : wxString("No device selected"));
    box->GetStaticBox()->Enable(sel >= 0);
  }

public:
  // Asks dms, unless it was asked in the last 30 seconds.
  void refresh() {
    wxLongLong now = wxGetLocalTimeMillis();
    if (asking || (asked != 0 && now - asked < 30000)) return;
    asking = true;
    asked = now;
    wxWeakRef<DevicesPage> self(this); // the window may be closed first
    bool started = DmsCommand::run({"service", "devices"}, [self](int status, const std::string &out, const std::string &err) {
      if (!self) return;
      self->asking = false;
      self->show(out, err, status);
    });
    if (!started) {
      asking = false;
      show("", "dms not found: " + std::string(dmsPath().utf8_str()), 1);
    }
  }

  DevicesPage(wxWindow *parent, std::function<void(wxStaticBoxSizer *)> settings) : wxPanel(parent) {
    auto *ds = new wxBoxSizer(wxVERTICAL);
    message = new wxStaticText(this, wxID_ANY, "");
    message->Hide();
    ds->Add(message, 0, wxEXPAND | wxLEFT | wxRIGHT | wxTOP, 10);
    list = new wxListCtrl(this, wxID_ANY, wxDefaultPosition, wxSize(-1, 130), wxLC_REPORT | wxLC_SINGLE_SEL);
    list->AppendColumn("Name", wxLIST_FORMAT_LEFT, 160);
    list->AppendColumn("Model", wxLIST_FORMAT_LEFT, 100);
    list->AppendColumn("Address", wxLIST_FORMAT_LEFT, 100);
    list->AppendColumn("Profiles", wxLIST_FORMAT_LEFT, 150);
    list->AppendColumn("Last connected", wxLIST_FORMAT_LEFT, 110);
    list->SetToolTip("Devices dms has seen on the network. Last connected: when the device last\n"
                     "browsed or played; Never: only seen. Profiles: the settings it got, in order.");
    ds->Add(list, 0, wxEXPAND | wxALL, 10);
    box = new wxStaticBoxSizer(wxVERTICAL, this, "No device selected");
    settings(box);
    ds->Add(box, 0, wxEXPAND | wxLEFT | wxRIGHT, 10);
    SetSizer(ds);
    list->Bind(wxEVT_LIST_ITEM_SELECTED, [this](wxListEvent &) { selectionChanged(); });
    list->Bind(wxEVT_LIST_ITEM_DESELECTED, [this](wxListEvent &) { selectionChanged(); });
  }
};

class Frame : public wxFrame {
  wxNotebook *nb;
  DevicesPage *devicesPage;
  wxTimer ticker;

  void field(wxWindow *parent, wxFlexGridSizer *g, const wxString &label, wxWindow *ctrl, const wxString &tip,
             int flag = wxALIGN_CENTER_VERTICAL) {
    auto *l = new wxStaticText(parent, wxID_ANY, label);
    l->SetToolTip(tip);
    ctrl->SetToolTip(tip);
    g->Add(l, 0, flag);
    g->Add(ctrl, 1, wxEXPAND);
  }

  // The devices are asked for only while their page is shown.
  void maybeRefresh() {
    if (IsShown() && !IsIconized() && nb->GetCurrentPage() == devicesPage) devicesPage->refresh();
  }

public:
  Frame() : wxFrame(nullptr, wxID_ANY, "dms", wxDefaultPosition, wxSize(680, 560)) {
    auto *root = new wxPanel(this);
    auto *rs = new wxBoxSizer(wxVERTICAL);
    auto *svc = new wxBoxSizer(wxHORIZONTAL);
    bool installed = !getenv("DMS_GUI_NOSERVICE"); // for screenshots
    auto *state = new wxStaticText(root, wxID_ANY, installed ? U("● dms is running as a service")
                                                             : U("○ dms is not installed as a service"));
    svc->Add(state, 1, wxALIGN_CENTER_VERTICAL);
    if (installed) {
      svc->Add(new wxButton(root, wxID_ANY, "Restart"), 0, wxLEFT, 6);
      svc->Add(new wxButton(root, wxID_ANY, "Stop"), 0, wxLEFT, 6);
    } else {
      auto *install = new wxButton(root, wxID_ANY, "Install");
      install->SetToolTip("Install dms as a service, started with the computer.");
      svc->Add(install, 0, wxLEFT, 6);
      auto *start = new wxButton(root, wxID_ANY, "Start");
      start->SetToolTip("Start dms now, without installing it.");
      svc->Add(start, 0, wxLEFT, 6);
    }
    rs->Add(svc, 0, wxEXPAND | wxALL, 8);
    nb = new wxNotebook(root, wxID_ANY);
    rs->Add(nb, 1, wxEXPAND);
    root->SetSizer(rs);
    const wxString langTip = U("Subtitles in these languages are offered first, in this order:\n"
                               "some TVs show only the first subtitles offered.");
    const wxString burnTip = U("Subtitles drawn into the picture of a converted video are always shown\n"
                               "and can't be turned off.\n\n"
                               "Image only: subtitles from Blu-ray and DVD are pictures, not text.\n"
                               "Devices take only text subtitles as files, so in a converted video\n"
                               "picture subtitles would be lost; they are drawn in instead, when\n"
                               "there are no text subtitles in a preferred language.\n"
                               "All: any subtitles, for devices that show no subtitle files.");

    // Sharing
    auto *share = new wxPanel(nb);
    auto *s = new wxBoxSizer(wxVERTICAL);
    auto *g = new wxFlexGridSizer(2, 8, 8);
    g->AddGrowableCol(1);
    auto *name = new wxTextCtrl(share, wxID_ANY, "");
    name->SetHint(U("dms: Marek on DESKTOP-EJK6E01"));
    field(share, g, "Server name:", name, "The name devices show for this server; empty: the default.");
    field(share, g, "Preferred subtitle languages:", new LanguageList(share, {"cze", "eng"}), langTip, wxALIGN_TOP | wxTOP);
    wxString charsets[] = {"(none)", "windows-1250", "iso-8859-2", "windows-1252"};
    auto *cs = new wxChoice(share, wxID_ANY, wxDefaultPosition, wxDefaultSize, 4, charsets);
    cs->SetSelection(1);
    field(share, g, "Fallback subtitle charset:", cs,
          "The character set of subtitle files that are neither UTF-8 nor UTF-16,\nsuch as older Czech ones (windows-1250).");
    s->Add(g, 0, wxEXPAND | wxALL, 10);

    s->Add(new wxStaticText(share, wxID_ANY, "Folders:"), 0, wxLEFT | wxRIGHT, 10);
    auto *fs = new wxBoxSizer(wxHORIZONTAL);
    auto *folders = new wxDataViewListCtrl(share, wxID_ANY);
    folders->AppendTextColumn("Folder", wxDATAVIEW_CELL_INERT, 260);
    folders->AppendTextColumn("Display name", wxDATAVIEW_CELL_EDITABLE, 180);
    folders->AppendItem({wxVariant("E:\\TV Shows"), wxVariant(U("Seriály"))});
    folders->AppendItem({wxVariant("E:\\Movies"), wxVariant("")});
    folders->SetToolTip("Folders served side by side. The display name is what devices show;\n"
                        "empty: the folder's own. Double-click or F2 to change it.");
    fs->Add(folders, 1, wxEXPAND);
    auto *fb = new wxBoxSizer(wxVERTICAL);
    fb->Add(new wxButton(share, wxID_ADD, "Add..."), 0, wxEXPAND);
    fb->Add(new wxButton(share, wxID_EDIT, "Rename"), 0, wxEXPAND | wxTOP, 6);
    fb->Add(new wxButton(share, wxID_REMOVE, "Remove"), 0, wxEXPAND | wxTOP, 6);
    fs->Add(fb, 0, wxLEFT, 8);
    s->Add(fs, 1, wxEXPAND | wxALL, 10);
    auto *b = new wxBoxSizer(wxHORIZONTAL);
    b->AddStretchSpacer();
    b->Add(new wxButton(share, wxID_APPLY, "Apply"));
    s->Add(b, 0, wxEXPAND | wxLEFT | wxRIGHT | wxBOTTOM, 10);
    share->SetSizer(s);
    nb->AddPage(share, "Sharing");

    // Devices
    devicesPage = new DevicesPage(nb, [&](wxStaticBoxSizer *box) {
      // per device settings: not wired to dms yet
      auto *bp = box->GetStaticBox();
      auto *dg = new wxFlexGridSizer(2, 8, 8);
      dg->AddGrowableCol(1);
      auto *langPanel = new wxPanel(bp);
      auto *lp = new wxBoxSizer(wxVERTICAL);
      auto *useDefault = new wxCheckBox(langPanel, wxID_ANY, "Use defaults (Czech, English)");
      useDefault->SetValue(true);
      auto *devLangs = new LanguageList(langPanel, {"cze", "eng"}, true);
      devLangs->Enable2(false);
      useDefault->Bind(wxEVT_CHECKBOX, [devLangs](wxCommandEvent &e) { devLangs->Enable2(!e.IsChecked()); });
      lp->Add(useDefault);
      lp->Add(devLangs, 0, wxEXPAND | wxTOP, 4);
      langPanel->SetSizer(lp);
      field(bp, dg, "Preferred subtitle languages:", langPanel,
            langTip + "\nFor this device only, unless the defaults are used.", wxALIGN_TOP | wxTOP);
      wxString onOff[] = {"Default (on)", "On", "Off"};
      auto *tc = new wxChoice(bp, wxID_ANY, wxDefaultPosition, wxDefaultSize, 3, onOff);
      tc->SetSelection(0);
      field(bp, dg, "Transcode unsupported formats:", tc,
            "Videos this device can't play are converted while playing.\n"
            "Default: as its profile and the settings for all devices have it.");
      wxString burn[] = {"Default (image only)", "Image only", "All", "None"};
      auto *bc = new wxChoice(bp, wxID_ANY, wxDefaultPosition, wxDefaultSize, 4, burn);
      bc->SetSelection(0);
      field(bp, dg, "Burn in subtitles when transcoding:", bc,
            burnTip + "\n\nDefault: as its profile and the settings for all devices have it.");
      box->Add(dg, 0, wxEXPAND | wxALL, 8);
    });
    nb->AddPage(devicesPage, "Devices");

    // Log
    auto *log = new wxTextCtrl(nb, wxID_ANY, U(
        "22:41:07 INFO HTTP server address=[::]:1338\n"
        "22:41:12 INFO device ip=192.168.1.13 model_name=UE55H6200 friendly_name=\"[TV]Samsung LED55\"\n"
        "22:41:15 INFO profiles client=192.168.1.13 profiles=\"samsung-ue55h6200 + All TVs\"\n"
        "22:43:02 INFO bookmark device=uuid:0a21fe81-… path=\"TV Shows/Fargo/Season 4/01.mkv\" seconds=97\n"),
        wxDefaultPosition, wxDefaultSize, wxTE_MULTILINE | wxTE_READONLY | wxHSCROLL);
    nb->AddPage(log, "Log");

    CreateStatusBar();
    if (const char *t = getenv("DMS_GUI_TAB")) nb->SetSelection(atoi(t)); // for screenshots
    nb->Bind(wxEVT_NOTEBOOK_PAGE_CHANGED, [this](wxBookCtrlEvent &e) {
      e.Skip();
      CallAfter([this] { maybeRefresh(); });
    });
    ticker.Bind(wxEVT_TIMER, [this](wxTimerEvent &) { maybeRefresh(); });
    ticker.Start(1000);
    CallAfter([this] { maybeRefresh(); });
  }
};

class App : public wxApp {
public:
  bool OnInit() override {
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
