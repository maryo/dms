// The dms service, the system's way (included by app.cpp, after Command):
//   Windows: a service run by WinSW (in this program, written out as
//   dms-service.exe) as LocalService, one for the computer; its wrapper, the
//   wrapper's settings and logs and, by default, dms's config and data in
//   %ProgramData%\dms. Whoever installed it may start and stop it without
//   being an administrator.
//   Linux: a systemd user service, kept running without a session
//   (loginctl enable-linger); its log in the journal.
// Callbacks are called on the GUI's thread.
#pragma once

#ifdef __WXMSW__
#include <aclapi.h>
#include <netfw.h>
#include <netlistmgr.h>
#include <sddl.h>
#else
#include <unistd.h>
#include <wx/tokenzr.h>
#endif

namespace service {

typedef std::function<void(const std::string &error)> Done; // "": done

// dms, beside this program.
static wxString dmsExe() {
  wxFileName f(wxStandardPaths::Get().GetExecutablePath());
#ifdef __WXMSW__
  f.SetFullName("dms.exe");
#else
  f.SetFullName("dms");
#endif
  return f.GetFullPath();
}

// The value of -config in a command line's arguments, "" none.
static wxString configArgument(const wxString &args) {
  int i = args.Find("-config");
  if (i == wxNOT_FOUND) return "";
  wxString rest = args.Mid(i + 7).Trim(false);
  if (rest.StartsWith("\"")) return rest.Mid(1).BeforeFirst('"');
  return rest.BeforeFirst(' ');
}

#ifdef __WXMSW__

// The service's name: dms; another for trying (DMS_GUI_SERVICE), given to
// the elevated instance too.
static wxString &serviceName() {
  static wxString n = [] {
    wxString v;
    return wxGetEnv("DMS_GUI_SERVICE", &v) && !v.empty() ? v : wxString("dms");
  }();
  return n;
}

// Runs f on a thread of its own (MinGW's std::thread is missing).
static void inBackground(std::function<void()> f) {
  auto *p = new std::function<void()>(std::move(f));
  HANDLE t = CreateThread(nullptr, 0, [](void *arg) -> DWORD {
    auto *f = (std::function<void()> *)arg;
    (*f)();
    delete f;
    return 0;
  }, p, 0, nullptr);
  if (t) CloseHandle(t);
  else {
    (*p)();
    delete p;
  }
}

// %ProgramData%\dms: the wrapper, its settings and logs.
static wxString folder() {
  wxString data;
  if (!wxGetEnv("ProgramData", &data)) data = "C:\\ProgramData";
  return data + "\\" + serviceName();
}
static wxString wrapperPath() { return folder() + "\\dms-service.exe"; }

// Where the config is by default: in the service's folder.
static wxString defaultConfig() { return folder() + "\\config.json"; }

static std::string winError(DWORD e) {
  wchar_t *msg = nullptr;
  // in English, as the rest; else in Windows' language
  DWORD flags = FORMAT_MESSAGE_ALLOCATE_BUFFER | FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS;
  if (!FormatMessageW(flags, nullptr, e, MAKELANGID(LANG_ENGLISH, SUBLANG_ENGLISH_US), (wchar_t *)&msg, 0, nullptr))
    FormatMessageW(flags, nullptr, e, 0, (wchar_t *)&msg, 0, nullptr);
  wxString s = msg ? wxString(msg) : wxString::Format("error %lu", e);
  LocalFree(msg);
  return utf8(s.Trim());
}

// The installed service's wrapper (its binary path), "" none.
static wxString installedWrapper() {
  SC_HANDLE m = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CONNECT);
  if (!m) return "";
  wxString path;
  if (SC_HANDLE s = OpenServiceW(m, serviceName().wc_str(), SERVICE_QUERY_CONFIG)) {
    DWORD n = 0;
    QueryServiceConfigW(s, nullptr, 0, &n);
    std::vector<char> buf(n);
    auto *c = (QUERY_SERVICE_CONFIGW *)buf.data();
    if (n && QueryServiceConfigW(s, c, n, &n)) {
      path = c->lpBinaryPathName;
      path.Trim().Trim(false);
      if (path.StartsWith("\"")) path = path.Mid(1).BeforeFirst('"');
    }
    CloseServiceHandle(s);
  }
  CloseServiceHandle(m);
  return path;
}

// The config the installed service runs dms with (its wrapper's settings'
// -config), "" none.
static wxString installedConfig() {
  wxString w = installedWrapper();
  if (w.empty()) return "";
  wxFileName xml(w);
  xml.SetExt("xml");
  wxFile f;
  wxString text;
  if (!wxFileExists(xml.GetFullPath()) || !f.Open(xml.GetFullPath()) || !f.ReadAll(&text, wxConvUTF8)) return "";
  int a = text.Find("<arguments>");
  if (a == wxNOT_FOUND) return "";
  wxString args = text.Mid(a + 11).BeforeFirst('<');
  args.Replace("&quot;", "\"");
  args.Replace("&amp;", "&");
  wxString c = configArgument(args);
  if (c.empty()) return "";
  wxFileName cf(c);
  if (cf.IsRelative()) cf.MakeAbsolute(wxFileName(w).GetPath());
  return cf.GetFullPath();
}

static std::string status() {
  SC_HANDLE m = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CONNECT);
  if (!m) return winError(GetLastError());
  SC_HANDLE s = OpenServiceW(m, serviceName().wc_str(), SERVICE_QUERY_STATUS);
  if (!s) {
    DWORD e = GetLastError();
    CloseServiceHandle(m);
    return e == ERROR_SERVICE_DOES_NOT_EXIST ? "not installed" : winError(e);
  }
  SERVICE_STATUS st;
  std::string r = !QueryServiceStatus(s, &st)                ? winError(GetLastError())
                  : st.dwCurrentState == SERVICE_RUNNING ||
                            st.dwCurrentState == SERVICE_START_PENDING
                      ? "running"
                      : "stopped";
  CloseServiceHandle(s);
  CloseServiceHandle(m);
  return r;
}

// Waits up to 30 seconds for the service to be in the state.
static bool waitFor(SC_HANDLE s, DWORD state) {
  for (int i = 0; i < 300; i++) {
    SERVICE_STATUS st;
    if (!QueryServiceStatus(s, &st)) return false;
    if (st.dwCurrentState == state) return true;
    Sleep(100);
  }
  return false;
}

// Starts, stops or restarts the service; ERROR_ACCESS_DENIED when this
// user may not.
static DWORD control(const std::string &action, std::string &err) {
  SC_HANDLE m = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CONNECT);
  if (!m) return GetLastError();
  SC_HANDLE s = OpenServiceW(m, serviceName().wc_str(), SERVICE_QUERY_STATUS | SERVICE_START | SERVICE_STOP);
  DWORD e = s ? 0 : GetLastError();
  if (s && action != "start") {
    SERVICE_STATUS st;
    if (QueryServiceStatus(s, &st) && st.dwCurrentState != SERVICE_STOPPED) {
      if (!ControlService(s, SERVICE_CONTROL_STOP, &st)) e = GetLastError();
      else if (!waitFor(s, SERVICE_STOPPED)) err = "it didn't stop in 30 seconds";
    }
  }
  if (s && !e && err.empty() && action != "stop") {
    if (!StartServiceW(s, 0, nullptr)) e = GetLastError();
    else if (!waitFor(s, SERVICE_RUNNING)) err = "it didn't start in 30 seconds";
  }
  if (e && e != ERROR_ACCESS_DENIED) err = winError(e);
  if (s) CloseServiceHandle(s);
  CloseServiceHandle(m);
  return e;
}

// The user's SID, as a string.
static wxString userSid() {
  HANDLE token;
  wxString sid;
  if (!OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &token)) return sid;
  DWORD n = 0;
  GetTokenInformation(token, TokenUser, nullptr, 0, &n);
  std::vector<char> buf(n);
  wchar_t *s = nullptr;
  if (n && GetTokenInformation(token, TokenUser, buf.data(), n, &n) &&
      ConvertSidToStringSidW(((TOKEN_USER *)buf.data())->User.Sid, &s)) {
    sid = s;
    LocalFree(s);
  }
  CloseHandle(token);
  return sid;
}

static wxString xmlText(wxString s) {
  s.Replace("&", "&amp;");
  s.Replace("<", "&lt;");
  s.Replace(">", "&gt;");
  s.Replace("\"", "&quot;");
  return s;
}

// The folder's access: the system and administrators full, LocalService
// and the user (sid) changing (dms's data, the user's settings), others
// none; its files and folders inheriting it.
static DWORD secureFolder(const wxString &dir, const wxString &sid) {
  wxString sddl = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;LS)(A;OICI;0x1301bf;;;" + sid + ")";
  PSECURITY_DESCRIPTOR sd = nullptr;
  if (!ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl.wc_str(), SDDL_REVISION_1, &sd, nullptr))
    return GetLastError();
  BOOL present, defaulted;
  PACL dacl = nullptr;
  GetSecurityDescriptorDacl(sd, &present, &dacl, &defaulted);
  DWORD e = SetNamedSecurityInfoW((wchar_t *)dir.wc_str(), SE_FILE_OBJECT,
                                  DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION, nullptr, nullptr,
                                  dacl, nullptr);
  LocalFree(sd);
  return e;
}

// Lets LocalService change the folder (its files and folders inheriting
// it), its other access kept: dms's settings and data outside the
// service's folder.
static DWORD allowLocalService(const wxString &dir) {
  PACL dacl = nullptr, newDacl = nullptr;
  PSECURITY_DESCRIPTOR sd = nullptr;
  DWORD e = GetNamedSecurityInfoW(dir.wc_str(), SE_FILE_OBJECT, DACL_SECURITY_INFORMATION, nullptr, nullptr, &dacl,
                                  nullptr, &sd);
  if (e) return e;
  PSID ls = nullptr;
  if (!ConvertStringSidToSidW(L"LS", &ls)) {
    e = GetLastError();
    LocalFree(sd);
    return e;
  }
  EXPLICIT_ACCESSW ea = {};
  ea.grfAccessPermissions = 0x1301bf; // modify
  ea.grfAccessMode = GRANT_ACCESS;
  ea.grfInheritance = SUB_CONTAINERS_AND_OBJECTS_INHERIT;
  ea.Trustee.TrusteeForm = TRUSTEE_IS_SID;
  ea.Trustee.TrusteeType = TRUSTEE_IS_WELL_KNOWN_GROUP;
  ea.Trustee.ptstrName = (LPWSTR)ls;
  e = SetEntriesInAclW(1, &ea, dacl, &newDacl);
  if (!e)
    e = SetNamedSecurityInfoW((wchar_t *)dir.wc_str(), SE_FILE_OBJECT, DACL_SECURITY_INFORMATION, nullptr, nullptr,
                              newDacl, nullptr);
  LocalFree(newDacl);
  LocalFree(ls);
  LocalFree(sd);
  return e;
}

// Lets the user (sid) query, start and stop the service.
static DWORD allowControl(SC_HANDLE s, const wxString &sid) {
  PSID psid = nullptr;
  if (!ConvertStringSidToSidW(sid.wc_str(), &psid)) return GetLastError();
  PACL dacl = nullptr, newDacl = nullptr;
  PSECURITY_DESCRIPTOR sd = nullptr;
  DWORD e = GetSecurityInfo(s, SE_SERVICE, DACL_SECURITY_INFORMATION, nullptr, nullptr, &dacl, nullptr, &sd);
  if (!e) {
    EXPLICIT_ACCESSW ea = {};
    ea.grfAccessPermissions = SERVICE_QUERY_STATUS | SERVICE_QUERY_CONFIG | SERVICE_START | SERVICE_STOP |
                              SERVICE_INTERROGATE | READ_CONTROL;
    ea.grfAccessMode = GRANT_ACCESS;
    ea.Trustee.TrusteeForm = TRUSTEE_IS_SID;
    ea.Trustee.TrusteeType = TRUSTEE_IS_USER;
    ea.Trustee.ptstrName = (wchar_t *)psid;
    e = SetEntriesInAclW(1, &ea, dacl, &newDacl);
  }
  if (!e) e = SetSecurityInfo(s, SE_SERVICE, DACL_SECURITY_INFORMATION, nullptr, nullptr, newDacl, nullptr);
  LocalFree(newDacl);
  LocalFree(sd);
  LocalFree(psid);
  return e;
}

static void netsh(const wxString &args) {
  wxString cmd = "netsh advfirewall firewall " + args;
  STARTUPINFOW si = {sizeof si};
  PROCESS_INFORMATION pi;
  std::vector<wchar_t> line(cmd.wc_str(), cmd.wc_str() + cmd.length() + 1);
  if (CreateProcessW(nullptr, line.data(), nullptr, nullptr, FALSE, CREATE_NO_WINDOW, nullptr, nullptr, &si, &pi)) {
    WaitForSingleObject(pi.hProcess, 30000);
    CloseHandle(pi.hThread);
    CloseHandle(pi.hProcess);
  }
}

// ---- the firewall: profiles as Windows has them (NET_FW_PROFILE2_*)

enum { fwDomain = 1, fwPrivate = 2, fwPublic = 4 };

// The networks installing allows dms on (see act): private ones, safe
// anywhere; others by the firewall's window.
static long installFirewall = fwPrivate;

static wxString serviceDms();

// The dms the installed service runs, "" none.
static wxString installedDms() { return installedWrapper().empty() ? wxString() : serviceDms(); }

// The installed service's dms (its wrapper's settings' executable), else
// the one beside this program.
static wxString serviceDms() {
  wxString w = installedWrapper();
  if (!w.empty()) {
    wxFileName xml(w);
    xml.SetExt("xml");
    wxFile f;
    wxString text;
    int a;
    if (f.Open(xml.GetFullPath()) && f.ReadAll(&text, wxConvUTF8) && (a = text.Find("<executable>")) != wxNOT_FOUND) {
      wxString exe = text.Mid(a + 12).BeforeFirst('<');
      exe.Replace("&amp;", "&");
      if (!exe.empty()) return exe;
    }
  }
  return dmsExe();
}

// What the firewall does to dms: the profiles of the networks the computer
// is on, those the firewall is on for, those rules let dms in on and those
// they block it on.
struct Firewall {
  std::string error; // "": known
  long current = 0, enabled = 0, allowed = 0, blocked = 0;

  // dms let in on every network the computer is on
  bool letsIn() const {
    long guarded = current & enabled;
    return (guarded & ~allowed) == 0 && (guarded & blocked) == 0;
  }
};

static const GUID clsidNetFwPolicy2 = {0xE2B3C97F, 0x6AE1, 0x41AC, {0x81, 0x7A, 0xF6, 0xF9, 0x21, 0x66, 0xD7, 0xDD}};
static const GUID iidNetFwPolicy2 = {0x98325047, 0xC671, 0x4174, {0x8D, 0x81, 0xDE, 0xFC, 0xD3, 0xF0, 0x31, 0x86}};
static const GUID iidNetFwRule = {0xAF230D27, 0xBABA, 0x4E42, {0xAC, 0xED, 0xF5, 0x24, 0xF2, 0x2C, 0xFC, 0xE2}};

static Firewall firewall() {
  Firewall fw;
  CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  INetFwPolicy2 *policy = nullptr;
  HRESULT hr = CoCreateInstance(clsidNetFwPolicy2, nullptr, CLSCTX_INPROC_SERVER, iidNetFwPolicy2, (void **)&policy);
  if (FAILED(hr)) {
    fw.error = winError(hr);
    return fw;
  }
  policy->get_CurrentProfileTypes(&fw.current);
  for (long p : {fwDomain, fwPrivate, fwPublic}) {
    VARIANT_BOOL on = VARIANT_FALSE;
    if (SUCCEEDED(policy->get_FirewallEnabled((NET_FW_PROFILE_TYPE2)p, &on)) && on) fw.enabled |= p;
  }
  wxString exe = serviceDms();
  INetFwRules *rules = nullptr;
  IUnknown *u = nullptr;
  IEnumVARIANT *e = nullptr;
  if (SUCCEEDED(policy->get_Rules(&rules)) && SUCCEEDED(rules->get__NewEnum(&u)) &&
      SUCCEEDED(u->QueryInterface(IID_IEnumVARIANT, (void **)&e))) {
    VARIANT v;
    VariantInit(&v);
    while (e->Next(1, &v, nullptr) == S_OK) {
      INetFwRule *r = nullptr;
      if (v.vt == VT_DISPATCH && v.pdispVal && SUCCEEDED(v.pdispVal->QueryInterface(iidNetFwRule, (void **)&r))) {
        BSTR app = nullptr;
        VARIANT_BOOL on = VARIANT_FALSE;
        NET_FW_RULE_DIRECTION dir;
        NET_FW_ACTION action;
        long profiles = 0;
        if (SUCCEEDED(r->get_ApplicationName(&app)) && app && exe.IsSameAs(wxString(app), false) &&
            SUCCEEDED(r->get_Enabled(&on)) && on && SUCCEEDED(r->get_Direction(&dir)) && dir == NET_FW_RULE_DIR_IN &&
            SUCCEEDED(r->get_Action(&action)) && SUCCEEDED(r->get_Profiles(&profiles)))
          (action == NET_FW_ACTION_ALLOW ? fw.allowed : fw.blocked) |= profiles;
        SysFreeString(app);
        r->Release();
      }
      VariantClear(&v);
    }
  }
  if (e) e->Release();
  if (u) u->Release();
  if (rules) rules->Release();
  policy->Release();
  return fw;
}

// The profiles as netsh takes them.
static wxString netshProfiles(long p) {
  wxString s;
  if (p & fwDomain) s += ",domain";
  if (p & fwPrivate) s += ",private";
  if (p & fwPublic) s += ",public";
  return s.Mid(1);
}

// The firewall's rule for dms (named as the service) made anew for the
// profiles, from the local subnet only (the internet's not let in, even
// without a router, as dms's default allowedIps); none for no profile. As
// an administrator.
static void setFirewall(long profiles) {
  netsh("delete rule name=" + quoteArg(serviceName()));
  if (profiles)
    netsh("add rule name=" + quoteArg(serviceName()) + " dir=in action=allow profile=" + netshProfiles(profiles) +
          " remoteip=localsubnet program=" + quoteArg(serviceDms()));
}

// The folder of the service's logs: logs beside its settings when they
// are outside the service's folder (dms-gui's folder: all there), else
// in the service's folder.
static wxString logFolderFor(const wxString &config) {
  wxString dir = wxFileName(config).GetPath();
  return (wxFileName(dir, "").SameAs(wxFileName(folder(), "")) ? folder() : dir) + "\\logs";
}

// The installed service's log folder (its wrapper's settings' <logpath>),
// else the service's folder's.
static wxString logFolder() {
  wxFile f;
  wxString text, xml = folder() + "\\dms-service.xml";
  int a;
  if (wxFileExists(xml) && f.Open(xml) && f.ReadAll(&text, wxConvUTF8) && (a = text.Find("<logpath>")) != wxNOT_FOUND) {
    wxString p = text.Mid(a + 9).BeforeFirst('<');
    p.Replace("&amp;", "&");
    p.Replace("%BASE%", folder());
    if (!p.empty()) return p;
  }
  return folder() + "\\logs";
}

// Installs the service, as an administrator: the folder secured, the
// wrapper and its settings in it, the service made (LocalService, started
// with the computer, restarted when it fails), the user (sid) let control
// it, dms let in by the firewall on the networks of the profiles (none:
// no rule), then started.
static std::string install(const wxString &config, const wxString &sid, long firewallProfiles) {
  wxString dir = folder();
  if (!wxFileName::Mkdir(dir, wxS_DIR_DEFAULT, wxPATH_MKDIR_FULL)) return utf8("can't make " + dir);
  if (DWORD e = secureFolder(dir, sid)) return winError(e);
  // settings elsewhere (beside dms-gui): dms let change them and its data
  // beside them
  wxString configDir = wxFileName(config).GetPath();
  if (!wxFileName(configDir, "").SameAs(wxFileName(dir, "")))
    if (DWORD e = allowLocalService(configDir)) return winError(e);
  // the wrapper: WinSW, in this program
  HRSRC res = FindResourceW(GetModuleHandleW(nullptr), L"DMS_WINSW", MAKEINTRESOURCEW(10)); // RT_RCDATA
  HGLOBAL loaded = res ? LoadResource(GetModuleHandleW(nullptr), res) : nullptr;
  if (!loaded) return "WinSW isn't in this program";
  wxFile w;
  if (!w.Create(wrapperPath(), true) || !w.Write(LockResource(loaded), SizeofResource(GetModuleHandleW(nullptr), res)))
    return utf8("can't write " + wrapperPath());
  w.Close();
  wxString xml = "<service>\r\n"
                 "  <id>" + xmlText(serviceName()) + "</id>\r\n"
                 "  <name>" + xmlText(serviceName()) + "</name>\r\n"
                 "  <description>dms, a DLNA media server</description>\r\n"
                 "  <executable>" + xmlText(dmsExe()) + "</executable>\r\n"
                 "  <arguments>-config " + xmlText("\"" + config + "\"") + "</arguments>\r\n"
                 "  <workingdirectory>%BASE%</workingdirectory>\r\n"
                 "  <stoptimeout>15 sec</stoptimeout>\r\n"
                 "  <logpath>" + xmlText(logFolderFor(config)) + "</logpath>\r\n"
                 "  <logname>dms</logname>\r\n"
                 "  <log mode=\"roll-by-size\">\r\n"
                 "    <sizeThreshold>5120</sizeThreshold>\r\n"
                 "    <keepFiles>2</keepFiles>\r\n"
                 "  </log>\r\n"
                 "</service>\r\n";
  wxFile f;
  wxString xmlPath = folder() + "\\dms-service.xml";
  if (!f.Create(xmlPath, true) || !f.Write(xml, wxConvUTF8)) return utf8("can't write " + xmlPath);
  f.Close();
  SC_HANDLE m = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CREATE_SERVICE);
  if (!m) return winError(GetLastError());
  wxString bin = "\"" + wrapperPath() + "\"";
  SC_HANDLE s = CreateServiceW(m, serviceName().wc_str(), serviceName().wc_str(), SERVICE_ALL_ACCESS, SERVICE_WIN32_OWN_PROCESS, SERVICE_AUTO_START,
                               SERVICE_ERROR_NORMAL, bin.wc_str(), nullptr, nullptr, nullptr,
                               L"NT AUTHORITY\\LocalService", L"");
  if (!s) {
    DWORD e = GetLastError();
    CloseServiceHandle(m);
    return winError(e);
  }
  SERVICE_DESCRIPTIONW d = {(wchar_t *)L"dms, a DLNA media server: shares videos, music and pictures with TVs."};
  ChangeServiceConfig2W(s, SERVICE_CONFIG_DESCRIPTION, &d);
  SC_ACTION restart[] = {{SC_ACTION_RESTART, 10000}, {SC_ACTION_RESTART, 10000}, {SC_ACTION_NONE, 0}};
  SERVICE_FAILURE_ACTIONSW fa = {3600, nullptr, nullptr, 3, restart};
  ChangeServiceConfig2W(s, SERVICE_CONFIG_FAILURE_ACTIONS, &fa);
  std::string err;
  if (DWORD e = allowControl(s, sid)) err = winError(e);
  if (firewallProfiles) {
    netsh("delete rule name=" + quoteArg(serviceName()));
    netsh("add rule name=" + quoteArg(serviceName()) + " dir=in action=allow profile=" +
          netshProfiles(firewallProfiles) + " remoteip=localsubnet program=" + quoteArg(dmsExe()));
  }
  if (err.empty() && !StartServiceW(s, 0, nullptr)) err = winError(GetLastError());
  else if (err.empty() && !waitFor(s, SERVICE_RUNNING)) err = "it didn't start in 30 seconds";
  CloseServiceHandle(s);
  CloseServiceHandle(m);
  return err;
}

// Stops and removes the service, as an administrator; its folder stays.
static std::string uninstall(bool firewallToo) {
  SC_HANDLE m = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CONNECT);
  if (!m) return winError(GetLastError());
  SC_HANDLE s = OpenServiceW(m, serviceName().wc_str(), SERVICE_QUERY_STATUS | SERVICE_STOP | DELETE);
  if (!s) {
    DWORD e = GetLastError();
    CloseServiceHandle(m);
    return winError(e);
  }
  SERVICE_STATUS st;
  if (QueryServiceStatus(s, &st) && st.dwCurrentState != SERVICE_STOPPED && ControlService(s, SERVICE_CONTROL_STOP, &st))
    waitFor(s, SERVICE_STOPPED);
  std::string err = DeleteService(s) ? "" : winError(GetLastError());
  CloseServiceHandle(s);
  CloseServiceHandle(m);
  if (firewallToo) setFirewall(0);
  return err;
}

// The elevated instance: dms-gui --service <name> <action> <error file>
// [install: config sid profiles | uninstall: [firewall] | firewall:
// profiles]; its exit code 0 when done, else the error in the file.
static int elevated(int argc, wxChar **argv) {
  if (argc < 5) return 1;
  // given the foreground by UAC: the window asking may take it back (a
  // window it shows then comes to the front, not behind others)
  AllowSetForegroundWindow(ASFW_ANY);
  serviceName() = argv[2];
  wxString action = argv[3], errFile = argv[4];
  std::string err;
  long profiles = argc > 5 ? wxAtol(argv[argc - 1]) : 0;
  if (action == "install" && argc > 7) err = install(argv[5], argv[6], profiles);
  else if (action == "uninstall") err = uninstall(argc > 5 && wxString(argv[5]) == "firewall");
  else if (action == "firewall") setFirewall(profiles);
  else if (control(utf8(action), err) && err.empty()) err = "access denied";
  if (!err.empty() && !errFile.empty()) {
    wxFile f;
    if (f.Create(errFile, true)) f.Write(U(err.c_str()), wxConvUTF8);
  }
  return err.empty() ? 0 : 1;
}

// Runs this program as an administrator (asking by UAC) for the action.
static void runElevated(const std::vector<wxString> &args, Done done) {
  wxString errFile = wxFileName::CreateTempFileName("dms-gui");
  wxString params = "--service " + quoteArg(serviceName()) + " " + quoteArg(args[0]) + " " + quoteArg(errFile);
  for (size_t i = 1; i < args.size(); i++) params += " " + quoteArg(args[i]);
  wxString exe = wxStandardPaths::Get().GetExecutablePath();
  SHELLEXECUTEINFOW info = {sizeof info};
  info.fMask = SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC;
  info.lpVerb = L"runas";
  info.lpFile = exe.wc_str();
  info.lpParameters = params.wc_str();
  info.nShow = SW_HIDE;
  if (!ShellExecuteExW(&info) || !info.hProcess) {
    wxRemoveFile(errFile);
    done(GetLastError() == ERROR_CANCELLED ? "cancelled" : "can't run as an administrator");
    return;
  }
  HANDLE h = info.hProcess;
  inBackground([h, errFile, done] {
    WaitForSingleObject(h, INFINITE);
    DWORD code = 1;
    GetExitCodeProcess(h, &code);
    CloseHandle(h);
    wxTheApp->CallAfter([code, errFile, done] {
      wxString err;
      wxFile f;
      if (code && f.Open(errFile)) f.ReadAll(&err, wxConvUTF8);
      f.Close();
      wxRemoveFile(errFile);
      done(code == 0 ? "" : err.empty() ? std::string("failed") : utf8(err));
    });
  });
}

// Lets dms in on the networks of the profiles (none: its rule removed),
// as an administrator.
static void setFirewallElevated(long profiles, Done done) {
  runElevated({"firewall", wxString::Format("%ld", profiles)}, done);
}

#else // systemd user service

static wxString unitPath() { return wxGetHomeDir() + "/.config/systemd/user/dms.service"; }

// Where the config is by default: in dms's data folder, ~/.dms.
static wxString defaultConfig() { return wxGetHomeDir() + "/.dms/config.json"; }

static std::string systemdQuote(const wxString &s) {
  wxString q = s;
  q.Replace("\\", "\\\\");
  q.Replace("\"", "\\\"");
  return utf8("\"" + q + "\"");
}

// The config the installed service runs dms with (its unit's ExecStart's
// -config), "" none.
static wxString installedConfig() {
  wxFile f;
  wxString text;
  if (!wxFileExists(unitPath()) || !f.Open(unitPath()) || !f.ReadAll(&text, wxConvUTF8)) return "";
  int i = text.Find("ExecStart=");
  if (i == wxNOT_FOUND) return "";
  wxString c = configArgument(text.Mid(i).BeforeFirst('\n'));
  c.Replace("\\\"", "\"");
  c.Replace("\\\\", "\\");
  return c;
}

// The dms the installed service runs (its unit's ExecStart's program), ""
// none.
static wxString installedDms() {
  wxFile f;
  wxString text;
  if (!wxFileExists(unitPath()) || !f.Open(unitPath()) || !f.ReadAll(&text, wxConvUTF8)) return "";
  int i = text.Find("ExecStart=");
  if (i == wxNOT_FOUND) return "";
  wxString line = text.Mid(i + 10).BeforeFirst('\n').Trim(false);
  if (!line.StartsWith("\"")) return line.BeforeFirst(' ');
  wxString exe;
  for (size_t k = 1; k < line.size() && line[k] != '"'; k++) {
    if (line[k] == '\\' && k + 1 < line.size()) k++;
    exe += line[k];
  }
  return exe;
}

#endif

// The service's state: "running", "stopped", "not installed",
// "unsupported" (why after ": "), else an error.
static void status(Done done) {
#ifdef __WXMSW__
  done(status());
#else
  if (geteuid() == 0) {
    done("unsupported: as root; run dms-gui as your user, the service runs as you");
    return;
  }
  Command::run("systemctl", {"--user", "show", "dms", "-p", "LoadState", "-p", "ActiveState", "--value"},
               [done](int code, const std::string &out, const std::string &err) {
                 if (code != 0) {
                   done("unsupported: " + (err.empty() ? std::string("no systemd") : utf8(firstLine(err))));
                   return;
                 }
                 bool loaded = out.compare(0, 7, "loaded\n") == 0;
                 bool active = out.find("\nactive") != std::string::npos ||
                               out.find("\nactivating") != std::string::npos;
                 done(!loaded ? "not installed" : active ? "running" : "stopped");
               });
#endif
}

#ifndef __WXMSW__
// ---- firewalld, the firewall of the distributions with one on by default
// (Fedora, openSUSE, RHEL and its kin): the zones of the computer's
// networks, and whether they let in dms's port (TCP) and SSDP (UDP 1900,
// firewalld's service ssdp), devices finding dms by it.

struct Firewalld {
  bool running = false;
  std::vector<wxString> zones, blocking; // active; those not letting dms in
};

// Whether the ports ("1025-65535/udp 1338/tcp") have the port.
static bool portIn(const std::string &ports, long port, const char *proto) {
  wxStringTokenizer t(U(ports.c_str()), " \n");
  while (t.HasMoreTokens()) {
    wxString p = t.GetNextToken(), range = p.BeforeFirst('/');
    long from, to;
    if (p.AfterFirst('/') != proto || !range.BeforeFirst('-').ToLong(&from)) continue;
    if (!range.AfterFirst('-').ToLong(&to)) to = from;
    if (port >= from && port <= to) return true;
  }
  return false;
}

// firewalld's state for dms on the port (none running: not running).
static void firewalld(long port, std::function<void(const Firewalld &)> done) {
  auto f = std::make_shared<Firewalld>();
  // the zones one after another: their ports and services
  auto check = std::make_shared<std::function<void(size_t)>>();
  *check = [f, port, done, check](size_t i) {
    if (i == f->zones.size()) {
      done(*f);
      return;
    }
    wxString zone = f->zones[i];
    Command::run("firewall-cmd", {"--zone=" + zone, "--list-ports"},
                 [f, port, done, check, i, zone](int, const std::string &ports, const std::string &) {
                   Command::run("firewall-cmd", {"--zone=" + zone, "--list-services"},
                                [f, port, check, i, zone, ports](int, const std::string &services, const std::string &) {
                                  bool ssdp = (" " + services + " ").find(" ssdp ") != std::string::npos ||
                                              (" " + services + "\n").find(" ssdp\n") != std::string::npos ||
                                              portIn(ports, 1900, "udp");
                                  if (!portIn(ports, port, "tcp") || !ssdp) f->blocking.push_back(zone);
                                  (*check)(i + 1);
                                });
                 });
  };
  Command::run("firewall-cmd", {"--state"}, [f, done, check](int code, const std::string &, const std::string &) {
    if (code != 0) {
      done(*f); // none, or not running
      return;
    }
    f->running = true;
    Command::run("firewall-cmd", {"--get-active-zones"}, [f, done, check](int, const std::string &out, const std::string &) {
      wxStringTokenizer lines(U(out.c_str()), "\n");
      while (lines.HasMoreTokens()) {
        wxString l = lines.GetNextToken();
        if (!l.empty() && l[0] != ' ' && l[0] != '\t') f->zones.push_back(l.BeforeFirst(' '));
      }
      if (!f->zones.empty()) {
        (*check)(0);
        return;
      }
      // no network in a zone of its own: the default one
      Command::run("firewall-cmd", {"--get-default-zone"}, [f, check](int, const std::string &out, const std::string &) {
        wxString z = U(out.c_str()).Trim();
        if (!z.empty()) f->zones.push_back(z);
        (*check)(0);
      });
    });
  });
}

// Lets dms in on the zones: its port and ssdp, for good; one password
// (pkexec).
static void allowFirewalld(long port, const std::vector<wxString> &zones, Done done) {
  std::vector<wxString> args{"sh", "-c",
                             "p=$1; shift; for z; do firewall-cmd --permanent --zone=\"$z\" --add-port=\"$p\"/tcp "
                             "--add-service=ssdp || exit 1; done; firewall-cmd --reload",
                             "sh", wxString::Format("%ld", port)};
  args.insert(args.end(), zones.begin(), zones.end());
  Command::run("pkexec", args, [done](int code, const std::string &, const std::string &err) {
    done(code == 0 ? "" : code == 126 ? "cancelled" : err.empty() ? std::string("failed") : utf8(firstLine(err)));
  });
}
#endif

#ifndef __WXMSW__
// Runs the commands one after another, as long as they succeed.
static void chain(std::shared_ptr<std::vector<std::vector<wxString>>> cmds, size_t i, Done done) {
  if (i == cmds->size()) {
    done("");
    return;
  }
  std::vector<wxString> args((*cmds)[i].begin() + 1, (*cmds)[i].end());
  Command::run((*cmds)[i][0], args, [cmds, i, done](int code, const std::string &, const std::string &err) {
    if (code != 0) done(err.empty() ? std::string("failed") : utf8(firstLine(err)));
    else chain(cmds, i + 1, done);
  });
}
#endif

// Starts, stops, restarts, installs (with the config file) or uninstalls
// the service, as an administrator where it needs one.
static void act(const std::string &action, const wxString &config, Done done) {
#ifdef __WXMSW__
  if (action == "install") {
    runElevated({"install", config, userSid(), wxString::Format("%ld", installFirewall)}, done);
    return;
  }
  if (action == "uninstall" || action == "uninstall+firewall") {
    runElevated({"uninstall", action == "uninstall+firewall" ? "firewall" : ""}, done);
    return;
  }
  inBackground([action, done] {
    std::string err;
    DWORD e = control(action, err);
    wxTheApp->CallAfter([action, e, err, done] {
      // the user who installed it may; others asked to be administrators
      if (e == ERROR_ACCESS_DENIED) runElevated({U(action.c_str())}, done);
      else done(err);
    });
  });
#else
  auto cmds = std::make_shared<std::vector<std::vector<wxString>>>();
  if (action == "install") {
    wxString unit = "[Unit]\n"
                    "Description=dms, a DLNA media server\n"
                    "Wants=network-online.target\n"
                    "After=network-online.target\n"
                    "\n"
                    "[Service]\n"
                    "ExecStart=" + U(systemdQuote(dmsExe()).c_str()) + " -config " + U(systemdQuote(config).c_str()) + "\n"
                    "Restart=on-failure\n"
                    "RestartSec=10\n"
                    "\n"
                    "[Install]\n"
                    "WantedBy=default.target\n";
    wxFileName::Mkdir(wxFileName(unitPath()).GetPath(), wxS_DIR_DEFAULT, wxPATH_MKDIR_FULL);
    wxFile f;
    if (!f.Create(unitPath(), true) || !f.Write(unit, wxConvUTF8)) {
      done(utf8("can't write " + unitPath()));
      return;
    }
    f.Close();
    *cmds = {{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", "dms"}};
    chain(cmds, 0, [done](const std::string &err) {
      if (!err.empty()) {
        done(err);
        return;
      }
      // running without a session too: by itself where the user may, else
      // asking (pkexec)
      wxString user = wxGetUserId();
      Command::run("loginctl", {"enable-linger"}, [done, user](int code, const std::string &, const std::string &) {
        if (code == 0) done("");
        else
          Command::run("pkexec", {"loginctl", "enable-linger", user},
                       [done](int code, const std::string &, const std::string &) {
                         done(code == 0 ? "" : "installed, but it runs only while you're logged in "
                                               "(loginctl enable-linger failed)");
                       });
      });
    });
    return;
  }
  if (action == "uninstall") {
    *cmds = {{"systemctl", "--user", "disable", "--now", "dms"}};
    chain(cmds, 0, [done](const std::string &err) {
      if (!err.empty()) {
        done(err);
        return;
      }
      wxRemoveFile(unitPath());
      Command::run("systemctl", {"--user", "daemon-reload"},
                   [done](int, const std::string &, const std::string &) { done(""); });
    });
    return;
  }
  *cmds = {{"systemctl", "--user", U(action.c_str()), "dms"}};
  chain(cmds, 0, done);
#endif
}

// The service's last log lines: done(ok, the lines or why not).
static void log(int lines, std::function<void(bool, const std::string &)> done) {
#ifdef __WXMSW__
  // dms logs to its error output, WinSW keeps it (where its settings'
  // <logpath> says), named dms (<logname>), dms-service by an earlier install
  wxString dir = logFolder();
  wxString path = dir + "\\dms.err.log";
  if (!wxFileExists(path)) path = dir + "\\dms-service.err.log";
  wxFile f;
  if (!wxFileExists(path)) {
    done(true, "");
    return;
  }
  if (!f.Open(path)) {
    done(false, utf8("can't read " + path));
    return;
  }
  wxFileOffset len = f.Length(), from = std::max<wxFileOffset>(0, len - 512 * 1024);
  f.Seek(from);
  std::string text(len - from, '\0');
  f.Read(&text[0], text.size());
  if (from > 0) text.erase(0, text.find('\n') + 1);
  size_t at = text.size();
  for (int n = 0; n <= lines && at != std::string::npos && at > 0; n++) at = text.rfind('\n', at - 1);
  if (at != std::string::npos && at > 0) text.erase(0, at + 1);
  done(true, text);
#else
  Command::run("journalctl", {"--user", "-u", "dms", "-n", wxString::Format("%d", lines), "-o", "cat", "--no-pager"},
               [done](int code, const std::string &out, const std::string &err) {
                 done(code == 0, code == 0 ? out : utf8(firstLine(err)));
               });
#endif
}

// The name of the network an interface is on, as the system shows it (on
// Windows the network's name, a Wi-Fi's its SSID; elsewhere
// NetworkManager's connection's): id is netid.Network.ID; "" none.
static wxString networkName(const wxString &id) {
  wxString name;
#ifdef __WXMSW__
  static const GUID clsid = {0xDCB00C01, 0x570F, 0x4A9B, {0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}};
  static const GUID iid = {0xDCB00000, 0x570F, 0x4A9B, {0x8D, 0x69, 0x19, 0x9F, 0xDB, 0xA5, 0x72, 0x3B}};
  CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);
  INetworkListManager *m = nullptr;
  IEnumNetworkConnections *e = nullptr;
  if (SUCCEEDED(CoCreateInstance(clsid, nullptr, CLSCTX_ALL, iid, (void **)&m)) &&
      SUCCEEDED(m->GetNetworkConnections(&e))) {
    INetworkConnection *c = nullptr;
    ULONG n = 0;
    while (name.empty() && e->Next(1, &c, &n) == S_OK && n) {
      GUID g;
      wchar_t text[64];
      INetwork *net = nullptr;
      BSTR b = nullptr;
      if (SUCCEEDED(c->GetAdapterId(&g)) && StringFromGUID2(g, text, 64) && id.IsSameAs(text, false) &&
          SUCCEEDED(c->GetNetwork(&net)) && SUCCEEDED(net->GetName(&b)) && b)
        name = b;
      SysFreeString(b);
      if (net) net->Release();
      c->Release();
    }
  }
  if (e) e->Release();
  if (m) m->Release();
#else
  wxArrayString out, err;
  if (wxExecute("nmcli -t -f DEVICE,NAME connection show --active", out, err, wxEXEC_SYNC | wxEXEC_NODISABLE) == 0)
    for (auto &l : out) {
      // device:name, colons in them escaped (\:)
      int colon = l.Find(':');
      if (colon != wxNOT_FOUND && l.Left(colon) == id) {
        name = l.Mid(colon + 1);
        name.Replace("\\:", ":");
      }
    }
#endif
  return name;
}

} // namespace service
