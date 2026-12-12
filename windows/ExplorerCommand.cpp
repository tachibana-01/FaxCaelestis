// Explorer receives the entire selection in one call. No managed runtime,
// file reads or contact with the transfer engine in the shell process.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <wrl.h>
#include <string>
#include <memory>

using namespace Microsoft::WRL;
// The extension may be installed machine-wide. Each user independently
// opts in to their own portable copy; never execute another user's path.
static HRESULT application(std::wstring& path) {
    path.resize(32768);
    DWORD bytes = static_cast<DWORD>(path.size() * sizeof(wchar_t));
    LSTATUS status = RegGetValueW(HKEY_CURRENT_USER, L"Software\\FaxCaelestis\\Explorer", L"Application",
        RRF_RT_REG_SZ, nullptr, path.data(), &bytes);
    if (status != ERROR_SUCCESS) return HRESULT_FROM_WIN32(status);
    path.resize(wcslen(path.c_str()));
    if (path.size() < 3 || path[1] != L':' || path[2] != L'\\' ||
        _wcsicmp(PathFindFileNameW(path.c_str()), L"FaxCaelestis.exe") != 0 ||
        GetFileAttributesW(path.c_str()) == INVALID_FILE_ATTRIBUTES) return HRESULT_FROM_WIN32(ERROR_FILE_NOT_FOUND);
    return S_OK;
}

static HRESULT launch(const std::wstring& exe, std::wstring& args) {
    STARTUPINFOW start{sizeof(start)};
    PROCESS_INFORMATION child{};
    if (!CreateProcessW(exe.c_str(), args.data(), nullptr, nullptr, FALSE, 0,
                        nullptr, nullptr, &start, &child)) return HRESULT_FROM_WIN32(GetLastError());
    CloseHandle(child.hThread);
    CloseHandle(child.hProcess);
    return S_OK;
}

#ifdef EXPLORER_LAUNCHER
// Optional activation of the auxiliary MSIX itself just opens the portable host.
int WINAPI wWinMain(HINSTANCE, HINSTANCE, PWSTR, int) {
    std::wstring exe;
    if (FAILED(application(exe))) return 1;
    std::wstring args = L"\"" + exe + L"\"";
    return FAILED(launch(exe, args));
}
#else
class __declspec(uuid("AE81DA69-2420-45BA-B7F3-FC83065D4068")) AddToArea final
    : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IExplorerCommand> {
public:
    IFACEMETHODIMP GetTitle(IShellItemArray*, PWSTR* text) override {
        return SHStrDupW(L"加入 FaxCaelestis 开放区", text);
    }
    IFACEMETHODIMP GetIcon(IShellItemArray*, PWSTR* text) override try {
        std::wstring exe;
        HRESULT hr = application(exe);
        return FAILED(hr) ? hr : SHStrDupW((exe + L",0").c_str(), text);
    } catch (...) { return E_OUTOFMEMORY; }
    IFACEMETHODIMP GetToolTip(IShellItemArray*, PWSTR* text) override {
        return SHStrDupW(L"在本机开放区登记所选文件和文件夹，供已获授权的设备读取", text);
    }
    IFACEMETHODIMP GetCanonicalName(GUID* name) override { *name = __uuidof(AddToArea); return S_OK; }
    IFACEMETHODIMP GetState(IShellItemArray* items, BOOL, EXPCMDSTATE* state) override try {
        std::wstring exe;
        DWORD count = 0;
        SFGAOF attrs = 0;
        *state = items && SUCCEEDED(application(exe)) && SUCCEEDED(items->GetCount(&count)) && count &&
            SUCCEEDED(items->GetAttributes(SIATTRIBFLAGS_AND, SFGAO_FILESYSTEM, &attrs)) &&
            (attrs & SFGAO_FILESYSTEM) ? ECS_ENABLED : ECS_HIDDEN;
        return S_OK;
    } catch (...) { return E_OUTOFMEMORY; }
    IFACEMETHODIMP Invoke(IShellItemArray* items, IBindCtx*) override try {
        DWORD count = 0;
        if (!items || FAILED(items->GetCount(&count)) || !count) return E_INVALIDARG;
        std::wstring exe;
        HRESULT hr = application(exe);
        if (FAILED(hr)) return hr;
        const std::wstring prefix = L"\"" + exe + L"\" --add-to-ra";
        std::wstring args = prefix;
        for (DWORD i = 0; i < count; ++i) {
            ComPtr<IShellItem> item;
            hr = items->GetItemAt(i, &item);
            if (FAILED(hr)) return hr;
            PWSTR raw = nullptr;
            hr = item->GetDisplayName(SIGDN_FILESYSPATH, &raw);
            if (FAILED(hr)) return hr;
            std::unique_ptr<wchar_t, decltype(&CoTaskMemFree)> owned(raw, CoTaskMemFree);
            if (!raw || !*raw || wcschr(raw, L'"')) return E_INVALIDARG;
            // A final backslash before a closing quote must be doubled for argv.
            std::wstring path(raw);
            if (path.back() == L'\\') path.push_back(L'\\');
            if (prefix.size() + path.size() + 3 >= 32767)
                return HRESULT_FROM_WIN32(ERROR_FILENAME_EXCED_RANGE);
            if (args.size() + path.size() + 3 >= 32767) {
                hr = launch(exe, args);
                if (FAILED(hr)) return hr;
                args = prefix;
            }
            args += L" \"" + path + L"\"";
        }
        return launch(exe, args);
    } catch (...) { return E_OUTOFMEMORY; }
    IFACEMETHODIMP GetFlags(EXPCMDFLAGS* flags) override { *flags = ECF_DEFAULT; return S_OK; }
    IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand** sub) override { *sub = nullptr; return E_NOTIMPL; }
};
CoCreatableClass(AddToArea);

#pragma comment(linker, "/EXPORT:DllGetClassObject,PRIVATE")
#pragma comment(linker, "/EXPORT:DllCanUnloadNow,PRIVATE")
STDAPI DllGetClassObject(REFCLSID cls, REFIID iid, void** out) {
    return Module<InProc>::GetModule().GetClassObject(cls, iid, out);
}
STDAPI DllCanUnloadNow() {
    return Module<InProc>::GetModule().Terminate() ? S_OK : S_FALSE;
}
#endif
