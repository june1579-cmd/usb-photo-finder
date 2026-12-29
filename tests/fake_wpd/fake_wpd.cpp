// 시험용 가짜 아이폰(Windows 쪽 모습). Windows 의 '휴대용 장치' 자리에 끼워 넣어 폴더 하나를 아이폰처럼 보이게 한다.
// 함수 순서와 인자, 이름표는 Windows SDK 의 PortableDeviceApi.h, PortableDevice.h 를 그대로 쓴다. 하나라도 다르게 부르면 실패한다.
// 컷박스의 가짜 안드로이드폰을 고쳐, 읽기·작은 사진·지우기를 흉내 낸다.
//
// 만들기: cl /LD /O2 /EHsc /std:c++17 /utf-8 fake_wpd.cpp ole32.lib oleaut32.lib
//        또는 x86_64-w64-mingw32-g++ -shared -O2 -static -I <Windows SDK 의 um 폴더> fake_wpd.cpp -o fake_wpd.dll -lole32 -loleaut32 -luuid
// 쓰기:   install() 을 부르면 이 프로그램 안에서만 진짜 대신 쓰인다. 등록 정보는 건드리지 않는다.
// FAKE_PHONE: 아이폰 노릇을 할 폴더. FAKE_FAULT: empty(잠겨서 비어 보임), denied(열기 거부), nodelete(지우기 거부), fixed(지울 수 없다고 표시), two(아이폰 둘), tags(꼬리표를 붙임)
#define INITGUID
#include <windows.h>
#include <ole2.h>
#include <propidl.h>
#include <propkeydef.h>
#include "PortableDeviceApi.h"
#include "PortableDevice.h"
#include <atomic>
#include <cstdio>
#include <map>
#include <string>
#include <vector>

#ifdef __MINGW32__                          // MSVC 는 헤더의 번호를 스스로 안다
__CRT_UUID_DECL(IPortableDeviceManager, 0xa1567595, 0x4c2f, 0x4574, 0xa6, 0xfa, 0xec, 0xef, 0x91, 0x7b, 0x9a, 0x40)
__CRT_UUID_DECL(IPortableDevice, 0x625e2df8, 0x6392, 0x4cf0, 0x9a, 0xd1, 0x3c, 0xfa, 0x5f, 0x17, 0x77, 0x5c)
__CRT_UUID_DECL(IPortableDeviceContent, 0x6a96ed84, 0x7c73, 0x4480, 0x99, 0x38, 0xbf, 0x5a, 0xf4, 0x77, 0xd4, 0x26)
__CRT_UUID_DECL(IPortableDeviceProperties, 0x7f6d695c, 0x03df, 0x4439, 0xa8, 0x09, 0x59, 0x26, 0x6b, 0xee, 0xe3, 0xa6)
__CRT_UUID_DECL(IPortableDeviceResources, 0xfd8878ac, 0xd841, 0x4d17, 0x89, 0x1c, 0xe6, 0x82, 0x9c, 0xdb, 0x69, 0x34)
__CRT_UUID_DECL(IEnumPortableDeviceObjectIDs, 0x10ece955, 0xcf41, 0x4728, 0xbf, 0xa0, 0x41, 0xee, 0xdf, 0x1b, 0xbf, 0x19)
__CRT_UUID_DECL(IPortableDeviceKeyCollection, 0xdada2357, 0xe0ad, 0x492e, 0x98, 0xdb, 0xdd, 0x61, 0xc5, 0x3b, 0xa3, 0x53)
__CRT_UUID_DECL(IPortableDevicePropVariantCollection, 0x89b2e422, 0x4f1b, 0x4316, 0xbc, 0xef, 0xa4, 0x4a, 0xfe, 0xa8, 0x3e, 0xb3)
__CRT_UUID_DECL(IPortableDeviceValues, 0x6848f6f2, 0x3155, 0x4f86, 0xb6, 0xf5, 0x26, 0x3e, 0xee, 0xab, 0x31, 0x43)
#endif

DEFINE_GUID(CLS_Manager, 0x0af10cec, 0x2ecd, 0x4b92, 0x95, 0x81, 0x34, 0xf6, 0xae, 0x06, 0x37, 0xf3);
DEFINE_GUID(CLS_DeviceFTM, 0xf7c0039a, 0x4762, 0x488a, 0xb4, 0xb3, 0x76, 0x0e, 0xf9, 0xa1, 0xba, 0x9b);
DEFINE_GUID(CLS_Values, 0x0c15d503, 0xd017, 0x47ce, 0x90, 0x16, 0x7b, 0x3f, 0x97, 0x87, 0x21, 0xcc);
DEFINE_GUID(CLS_Keys, 0xde2d022d, 0x2480, 0x43be, 0x97, 0xf0, 0xd1, 0xfa, 0x2c, 0xf9, 0x8f, 0x4f);
DEFINE_GUID(CLS_List, 0x08a99e2f, 0x6d6d, 0x4b80, 0xaf, 0x5a, 0xba, 0xf2, 0xbc, 0xbe, 0x4c, 0xb9);

static std::atomic<long> live{0};          // 놓아 주지 않은 개체 수
static const wchar_t *IPHONE = L"\\\\?\\usb#vid_05ac&pid_12a8&mi_00#6&11&0&0000#{6ac27878-a6fa-4155-ba85-f98f491d4f33}";
static const wchar_t *IPAD = L"\\\\?\\usb#vid_05ac&pid_12ab&mi_00#6&22&0&0000#{6ac27878-a6fa-4155-ba85-f98f491d4f33}";
static const wchar_t *GALAXY = L"\\\\?\\usb#vid_04e8&pid_6860&mi_00#6&2a0c5f1&0&0000#{6ac27878-a6fa-4155-ba85-f98f491d4f33}";
static const wchar_t *STICK = L"\\\\?\\swd#wpdbusenum#_??_usbstor#disk&ven_sandisk#{6ac27878-a6fa-4155-ba85-f98f491d4f33}";

static std::wstring env(const wchar_t *n) { wchar_t b[1024] = L""; GetEnvironmentVariableW(n, b, 1024); return b; }
static bool fault(const wchar_t *kind) { return env(L"FAKE_FAULT") == kind; }
static LPWSTR dup(const std::wstring &s) { LPWSTR p = (LPWSTR)CoTaskMemAlloc((s.size() + 1) * 2); memcpy(p, s.c_str(), (s.size() + 1) * 2); return p; }

template <class I> struct Base : I {
    std::atomic<ULONG> n{1};
    Base() { live++; }
    virtual ~Base() { live--; }
    ULONG STDMETHODCALLTYPE AddRef() override { return ++n; }
    ULONG STDMETHODCALLTYPE Release() override { ULONG r = --n; if (!r) delete this; return r; }
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID id, void **out) override {
        if (id == IID_IUnknown || id == __uuidof(I)) { *out = static_cast<I *>(this); AddRef(); return S_OK; }
        *out = nullptr; return E_NOINTERFACE;
    }
};
struct KeyLess { bool operator()(const PROPERTYKEY &a, const PROPERTYKEY &b) const { int c = memcmp(&a.fmtid, &b.fmtid, 16); return c ? c < 0 : a.pid < b.pid; } };
struct Item { int kind; std::wstring text; unsigned long long number; GUID guid; double date; };       // kind: 1 글, 2 수, 3 큰 수, 4 식별자, 5 날짜, 6 예·아니오
#define NO { return E_NOTIMPL; }
static const HRESULT NONE = HRESULT_FROM_WIN32(ERROR_NOT_FOUND);

struct Values : Base<IPortableDeviceValues> {
    std::map<PROPERTYKEY, Item, KeyLess> m;
    template <class F> HRESULT get(REFPROPERTYKEY k, int kind, F f) { auto i = m.find(k); if (i == m.end() || i->second.kind != kind) return NONE; f(i->second); return S_OK; }
    HRESULT STDMETHODCALLTYPE GetCount(DWORD *c) override { *c = m.size(); return S_OK; }
    HRESULT STDMETHODCALLTYPE GetAt(DWORD, PROPERTYKEY *, PROPVARIANT *) override NO
    HRESULT STDMETHODCALLTYPE SetValue(REFPROPERTYKEY, const PROPVARIANT *) override NO
    HRESULT STDMETHODCALLTYPE GetValue(REFPROPERTYKEY k, PROPVARIANT *v) override {
        auto i = m.find(k); if (i == m.end()) return NONE;
        PropVariantInit(v);
        switch (i->second.kind) {
        case 1: v->vt = VT_LPWSTR; v->pwszVal = dup(i->second.text); break;
        case 3: v->vt = VT_UI8; v->uhVal.QuadPart = i->second.number; break;
        case 5: v->vt = VT_DATE; v->date = i->second.date; break;
        default: v->vt = VT_UI4; v->ulVal = (ULONG)i->second.number;
        }
        return S_OK;
    }
    HRESULT STDMETHODCALLTYPE SetStringValue(REFPROPERTYKEY k, LPCWSTR v) override { m[k] = {1, v, 0, {}, 0}; return S_OK; }
    HRESULT STDMETHODCALLTYPE GetStringValue(REFPROPERTYKEY k, LPWSTR *v) override { *v = nullptr; return get(k, 1, [&](Item &i) { *v = dup(i.text); }); }
    HRESULT STDMETHODCALLTYPE SetUnsignedIntegerValue(REFPROPERTYKEY k, ULONG v) override { m[k] = {2, L"", v, {}, 0}; return S_OK; }
    HRESULT STDMETHODCALLTYPE GetUnsignedIntegerValue(REFPROPERTYKEY k, ULONG *v) override { return get(k, 2, [&](Item &i) { *v = (ULONG)i.number; }); }
    HRESULT STDMETHODCALLTYPE SetSignedIntegerValue(REFPROPERTYKEY, LONG) override NO
    HRESULT STDMETHODCALLTYPE GetSignedIntegerValue(REFPROPERTYKEY, LONG *) override NO
    HRESULT STDMETHODCALLTYPE SetUnsignedLargeIntegerValue(REFPROPERTYKEY k, ULONGLONG v) override { m[k] = {3, L"", v, {}, 0}; return S_OK; }
    HRESULT STDMETHODCALLTYPE GetUnsignedLargeIntegerValue(REFPROPERTYKEY k, ULONGLONG *v) override { return get(k, 3, [&](Item &i) { *v = i.number; }); }
    HRESULT STDMETHODCALLTYPE SetSignedLargeIntegerValue(REFPROPERTYKEY, LONGLONG) override NO
    HRESULT STDMETHODCALLTYPE GetSignedLargeIntegerValue(REFPROPERTYKEY, LONGLONG *) override NO
    HRESULT STDMETHODCALLTYPE SetFloatValue(REFPROPERTYKEY, FLOAT) override NO
    HRESULT STDMETHODCALLTYPE GetFloatValue(REFPROPERTYKEY, FLOAT *) override NO
    HRESULT STDMETHODCALLTYPE SetErrorValue(REFPROPERTYKEY, HRESULT) override NO
    HRESULT STDMETHODCALLTYPE GetErrorValue(REFPROPERTYKEY, HRESULT *) override NO
    HRESULT STDMETHODCALLTYPE SetKeyValue(REFPROPERTYKEY, REFPROPERTYKEY) override NO
    HRESULT STDMETHODCALLTYPE GetKeyValue(REFPROPERTYKEY, PROPERTYKEY *) override NO
    HRESULT STDMETHODCALLTYPE SetBoolValue(REFPROPERTYKEY k, BOOL v) override { m[k] = {6, L"", (unsigned)v, {}, 0}; return S_OK; }
    HRESULT STDMETHODCALLTYPE GetBoolValue(REFPROPERTYKEY k, BOOL *v) override { return get(k, 6, [&](Item &i) { *v = i.number ? TRUE : FALSE; }); }
    HRESULT STDMETHODCALLTYPE SetIUnknownValue(REFPROPERTYKEY, IUnknown *) override NO
    HRESULT STDMETHODCALLTYPE GetIUnknownValue(REFPROPERTYKEY, IUnknown **) override NO
    HRESULT STDMETHODCALLTYPE SetGuidValue(REFPROPERTYKEY k, REFGUID v) override { m[k] = {4, L"", 0, v, 0}; return S_OK; }
    HRESULT STDMETHODCALLTYPE GetGuidValue(REFPROPERTYKEY k, GUID *v) override { return get(k, 4, [&](Item &i) { *v = i.guid; }); }
    HRESULT STDMETHODCALLTYPE SetBufferValue(REFPROPERTYKEY, BYTE *, DWORD) override NO
    HRESULT STDMETHODCALLTYPE GetBufferValue(REFPROPERTYKEY, BYTE **, DWORD *) override NO
    HRESULT STDMETHODCALLTYPE SetIPortableDeviceValuesValue(REFPROPERTYKEY, IPortableDeviceValues *) override NO
    HRESULT STDMETHODCALLTYPE GetIPortableDeviceValuesValue(REFPROPERTYKEY, IPortableDeviceValues **) override NO
    HRESULT STDMETHODCALLTYPE SetIPortableDevicePropVariantCollectionValue(REFPROPERTYKEY, IPortableDevicePropVariantCollection *) override NO
    HRESULT STDMETHODCALLTYPE GetIPortableDevicePropVariantCollectionValue(REFPROPERTYKEY, IPortableDevicePropVariantCollection **) override NO
    HRESULT STDMETHODCALLTYPE SetIPortableDeviceKeyCollectionValue(REFPROPERTYKEY, IPortableDeviceKeyCollection *) override NO
    HRESULT STDMETHODCALLTYPE GetIPortableDeviceKeyCollectionValue(REFPROPERTYKEY, IPortableDeviceKeyCollection **) override NO
    HRESULT STDMETHODCALLTYPE SetIPortableDeviceValuesCollectionValue(REFPROPERTYKEY, IPortableDeviceValuesCollection *) override NO
    HRESULT STDMETHODCALLTYPE GetIPortableDeviceValuesCollectionValue(REFPROPERTYKEY, IPortableDeviceValuesCollection **) override NO
    HRESULT STDMETHODCALLTYPE RemoveValue(REFPROPERTYKEY) override NO
    HRESULT STDMETHODCALLTYPE CopyValuesFromPropertyStore(IPropertyStore *) override NO
    HRESULT STDMETHODCALLTYPE CopyValuesToPropertyStore(IPropertyStore *) override NO
    HRESULT STDMETHODCALLTYPE Clear() override { m.clear(); return S_OK; }
};

struct Keys : Base<IPortableDeviceKeyCollection> {
    std::vector<PROPERTYKEY> k;
    HRESULT STDMETHODCALLTYPE GetCount(DWORD *c) override { *c = k.size(); return S_OK; }
    HRESULT STDMETHODCALLTYPE GetAt(DWORD i, PROPERTYKEY *out) override { if (i >= k.size()) return E_INVALIDARG; *out = k[i]; return S_OK; }
    HRESULT STDMETHODCALLTYPE Add(REFPROPERTYKEY key) override { k.push_back(key); return S_OK; }
    HRESULT STDMETHODCALLTYPE Clear() override { k.clear(); return S_OK; }
    HRESULT STDMETHODCALLTYPE RemoveAt(DWORD) override NO
};

struct List : Base<IPortableDevicePropVariantCollection> {
    std::vector<PROPVARIANT> v;
    ~List() { for (auto &x : v) PropVariantClear(&x); }
    HRESULT STDMETHODCALLTYPE GetCount(DWORD *c) override { *c = v.size(); return S_OK; }
    HRESULT STDMETHODCALLTYPE GetAt(DWORD i, PROPVARIANT *out) override { if (i >= v.size()) return E_INVALIDARG; return PropVariantCopy(out, &v[i]); }
    HRESULT STDMETHODCALLTYPE Add(const PROPVARIANT *in) override {
        if (!v.empty() && v[0].vt != in->vt) return E_INVALIDARG;
        PROPVARIANT c; PropVariantInit(&c); HRESULT hr = PropVariantCopy(&c, in); if (SUCCEEDED(hr)) v.push_back(c); return hr;
    }
    HRESULT STDMETHODCALLTYPE GetType(VARTYPE *t) override { *t = v.empty() ? VT_EMPTY : v[0].vt; return S_OK; }
    HRESULT STDMETHODCALLTYPE ChangeType(const VARTYPE) override NO
    HRESULT STDMETHODCALLTYPE Clear() override NO
    HRESULT STDMETHODCALLTYPE RemoveAt(DWORD) override NO
};

// ---------------------------------------------------------------- 아이폰 안의 폴더
static std::map<std::wstring, std::wstring> paths;       // 번호 → 진짜 폴더 안의 자리
static std::wstring id_of(const std::wstring &path) {
    for (auto &p : paths) if (p.second == path) return p.first;
    wchar_t b[32]; swprintf(b, 32, L"o%X", (unsigned)(0x100 + paths.size()));
    paths[b] = path; return b;
}
static bool known(LPCWSTR id, std::wstring &path) {
    if (paths.empty()) paths[L"s10001"] = env(L"FAKE_PHONE");
    auto i = paths.find(id); if (i == paths.end()) return false;
    path = i->second; return true;
}

struct Enum : Base<IEnumPortableDeviceObjectIDs> {
    std::vector<std::wstring> ids; size_t at = 0;
    HRESULT STDMETHODCALLTYPE Next(ULONG c, LPWSTR *out, ULONG *got) override {
        ULONG k = 0;
        while (k < c && k < 7 && at < ids.size()) out[k++] = dup(ids[at++]);      // 진짜 휴대폰처럼 청한 것보다 적게 줄 때가 있다
        if (got) *got = k;
        return at >= ids.size() && k < c ? S_FALSE : S_OK;
    }
    HRESULT STDMETHODCALLTYPE Skip(ULONG) override NO
    HRESULT STDMETHODCALLTYPE Reset() override NO
    HRESULT STDMETHODCALLTYPE Clone(IEnumPortableDeviceObjectIDs **) override NO
    HRESULT STDMETHODCALLTYPE Cancel() override NO
};

struct Props : Base<IPortableDeviceProperties> {
    HRESULT STDMETHODCALLTYPE GetSupportedProperties(LPCWSTR, IPortableDeviceKeyCollection **) override NO
    HRESULT STDMETHODCALLTYPE GetPropertyAttributes(LPCWSTR, REFPROPERTYKEY, IPortableDeviceValues **) override NO
    HRESULT STDMETHODCALLTYPE GetValues(LPCWSTR id, IPortableDeviceKeyCollection *keys, IPortableDeviceValues **out) override {
        std::wstring path; WIN32_FILE_ATTRIBUTE_DATA a;
        if (!known(id, path) || !GetFileAttributesExW(path.c_str(), GetFileExInfoStandard, &a)) return NONE;
        Values *v = new Values;
        bool dir = a.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY;
        if (!wcscmp(id, L"s10001")) {
            v->SetStringValue(WPD_OBJECT_NAME, L"Internal Storage");
            v->SetGuidValue(WPD_OBJECT_CONTENT_TYPE, WPD_CONTENT_TYPE_FUNCTIONAL_OBJECT);
        } else {
            std::wstring name = path.substr(path.find_last_of(L'\\') + 1);
            v->SetStringValue(WPD_OBJECT_ORIGINAL_FILE_NAME, name.c_str());
            v->SetStringValue(WPD_OBJECT_NAME, name.substr(0, name.find_last_of(L'.')).c_str());
            v->SetGuidValue(WPD_OBJECT_CONTENT_TYPE, dir ? WPD_CONTENT_TYPE_FOLDER : WPD_CONTENT_TYPE_IMAGE);
            v->SetBoolValue(WPD_OBJECT_CAN_DELETE, !dir && !fault(L"fixed"));
            if (!dir) {
                v->SetUnsignedLargeIntegerValue(WPD_OBJECT_SIZE, (unsigned long long)a.nFileSizeHigh << 32 | a.nFileSizeLow);
                SYSTEMTIME s; double when = 0; FileTimeToSystemTime(&a.ftLastWriteTime, &s); SystemTimeToVariantTime(&s, &when);
                v->m[WPD_OBJECT_DATE_CREATED] = {5, L"", 0, {}, when};
                if (fault(L"tags")) v->SetStringValue(WPD_OBJECT_KEYWORDS, (L"CFN^" + name + L"&FPRINT^0&D^1.5&RUUID^1b2c3d4e-1111-2222-3333-444455556666/L0/001&G^+0.0,+0.0,+0&ON^바다 & " + name).c_str());
            }
        }
        if (keys) {                                       // 청한 것만 돌려준다
            std::map<PROPERTYKEY, Item, KeyLess> some; DWORD c = 0; PROPERTYKEY k;
            keys->GetCount(&c);
            for (DWORD i = 0; i < c; i++) if (SUCCEEDED(keys->GetAt(i, &k)) && v->m.count(k)) some[k] = v->m[k];
            v->m = some;
        }
        *out = v; return S_FALSE;                         // 모르는 이름표가 섞여 있으면 S_FALSE 다
    }
    HRESULT STDMETHODCALLTYPE SetValues(LPCWSTR, IPortableDeviceValues *, IPortableDeviceValues **) override NO
    HRESULT STDMETHODCALLTYPE Delete(LPCWSTR, IPortableDeviceKeyCollection *) override NO
    HRESULT STDMETHODCALLTYPE Cancel() override NO
};

struct Resources : Base<IPortableDeviceResources> {
    HRESULT STDMETHODCALLTYPE GetSupportedResources(LPCWSTR, IPortableDeviceKeyCollection **) override NO
    HRESULT STDMETHODCALLTYPE GetResourceAttributes(LPCWSTR, REFPROPERTYKEY, IPortableDeviceValues **) override NO
    HRESULT STDMETHODCALLTYPE GetStream(LPCWSTR id, REFPROPERTYKEY k, const DWORD mode, DWORD *best, IStream **out) override {
        std::wstring path;
        if (!known(id, path)) return NONE;
        if (mode != STGM_READ || memcmp(&k.fmtid, &WPD_RESOURCE_THUMBNAIL.fmtid, 16) || k.pid != WPD_RESOURCE_THUMBNAIL.pid) return E_INVALIDARG;
        IStream *s = nullptr; HRESULT hr = CreateStreamOnHGlobal(nullptr, TRUE, &s);
        if (FAILED(hr)) return hr;
        std::string body = "\xFF\xD8\xFF 작은 사진: " + std::string(path.begin(), path.end()) + std::string(100000, 'x');
        s->Write(body.data(), body.size(), nullptr); LARGE_INTEGER z = {}; s->Seek(z, STREAM_SEEK_SET, nullptr);
        if (best) *best = 262144;
        *out = s; return S_OK;
    }
    HRESULT STDMETHODCALLTYPE Delete(LPCWSTR, IPortableDeviceKeyCollection *) override NO
    HRESULT STDMETHODCALLTYPE Cancel() override NO
    HRESULT STDMETHODCALLTYPE CreateResource(IPortableDeviceValues *, IStream **, DWORD *, LPWSTR *) override NO
};

struct Content : Base<IPortableDeviceContent> {
    HRESULT STDMETHODCALLTYPE EnumObjects(const DWORD flags, LPCWSTR id, IPortableDeviceValues *filter, IEnumPortableDeviceObjectIDs **out) override {
        if (flags || filter) return E_INVALIDARG;
        Enum *e = new Enum; std::wstring path;
        if (!wcscmp(id, WPD_DEVICE_OBJECT_ID)) { if (!fault(L"empty")) e->ids.push_back(L"s10001"); known(L"", path); }
        else {
            if (!known(id, path)) { e->Release(); return NONE; }
            WIN32_FIND_DATAW f; HANDLE h = FindFirstFileW((path + L"\\*").c_str(), &f);
            if (h != INVALID_HANDLE_VALUE) { do if (wcscmp(f.cFileName, L".") && wcscmp(f.cFileName, L"..")) e->ids.push_back(id_of(path + L"\\" + f.cFileName)); while (FindNextFileW(h, &f)); FindClose(h); }
        }
        *out = e; return S_OK;
    }
    HRESULT STDMETHODCALLTYPE Properties(IPortableDeviceProperties **out) override { *out = new Props; return S_OK; }
    HRESULT STDMETHODCALLTYPE Transfer(IPortableDeviceResources **out) override { *out = new Resources; return S_OK; }
    HRESULT STDMETHODCALLTYPE CreateObjectWithPropertiesOnly(IPortableDeviceValues *, LPWSTR *) override NO
    HRESULT STDMETHODCALLTYPE CreateObjectWithPropertiesAndData(IPortableDeviceValues *, IStream **, DWORD *, LPWSTR *) override NO
    HRESULT STDMETHODCALLTYPE Delete(const DWORD options, IPortableDevicePropVariantCollection *ids, IPortableDevicePropVariantCollection **results) override {
        DWORD c = 0; if (options != PORTABLE_DEVICE_DELETE_NO_RECURSION || !ids || FAILED(ids->GetCount(&c)) || !c) return E_INVALIDARG;
        List *r = new List; bool bad = false;
        for (DWORD i = 0; i < c; i++) {
            PROPVARIANT p; PropVariantInit(&p); std::wstring path; HRESULT hr = S_OK;
            if (FAILED(ids->GetAt(i, &p)) || p.vt != VT_LPWSTR) hr = E_INVALIDARG;
            else if (fault(L"nodelete")) hr = E_ACCESSDENIED;
            else if (!known(p.pwszVal, path) || !DeleteFileW(path.c_str())) hr = NONE;
            PropVariantClear(&p);
            PROPVARIANT e; PropVariantInit(&e); e.vt = VT_ERROR; e.scode = hr; r->Add(&e); bad |= FAILED(hr);
        }
        if (results) *results = r; else r->Release();
        return bad ? S_FALSE : S_OK;
    }
    HRESULT STDMETHODCALLTYPE GetObjectIDsFromPersistentUniqueIDs(IPortableDevicePropVariantCollection *, IPortableDevicePropVariantCollection **) override NO
    HRESULT STDMETHODCALLTYPE Cancel() override NO
    HRESULT STDMETHODCALLTYPE Move(IPortableDevicePropVariantCollection *, LPCWSTR, IPortableDevicePropVariantCollection **) override NO
    HRESULT STDMETHODCALLTYPE Copy(IPortableDevicePropVariantCollection *, LPCWSTR, IPortableDevicePropVariantCollection **) override NO
};

struct Device : Base<IPortableDevice> {
    bool open = false;
    HRESULT STDMETHODCALLTYPE Open(LPCWSTR id, IPortableDeviceValues *in) override {
        LPWSTR name = nullptr; ULONG major = 0, minor = 9, rev = 9, sq = 0;
        if (wcscmp(id, IPHONE)) return HRESULT_FROM_WIN32(ERROR_FILE_NOT_FOUND);
        if (!in || FAILED(in->GetStringValue(WPD_CLIENT_NAME, &name)) || FAILED(in->GetUnsignedIntegerValue(WPD_CLIENT_MAJOR_VERSION, &major)) || FAILED(in->GetUnsignedIntegerValue(WPD_CLIENT_MINOR_VERSION, &minor))
            || FAILED(in->GetUnsignedIntegerValue(WPD_CLIENT_REVISION, &rev)) || FAILED(in->GetUnsignedIntegerValue(WPD_CLIENT_SECURITY_QUALITY_OF_SERVICE, &sq)) || sq != SECURITY_IMPERSONATION) return E_INVALIDARG;
        CoTaskMemFree(name);
        if (fault(L"denied")) return E_ACCESSDENIED;
        open = true; return S_OK;
    }
    HRESULT STDMETHODCALLTYPE SendCommand(const DWORD, IPortableDeviceValues *, IPortableDeviceValues **) override NO
    HRESULT STDMETHODCALLTYPE Content(IPortableDeviceContent **out) override { if (!open) return E_FAIL; *out = new ::Content; return S_OK; }
    HRESULT STDMETHODCALLTYPE Capabilities(IPortableDeviceCapabilities **) override NO
    HRESULT STDMETHODCALLTYPE Cancel() override NO
    HRESULT STDMETHODCALLTYPE Close() override { open = false; return S_OK; }
    HRESULT STDMETHODCALLTYPE Advise(const DWORD, IPortableDeviceEventCallback *, IPortableDeviceValues *, LPWSTR *) override NO
    HRESULT STDMETHODCALLTYPE Unadvise(LPCWSTR) override NO
    HRESULT STDMETHODCALLTYPE GetPnPDeviceID(LPWSTR *) override NO
};

struct Manager : Base<IPortableDeviceManager> {
    bool fresh = false;
    HRESULT STDMETHODCALLTYPE GetDevices(LPWSTR *ids, DWORD *c) override {
        std::vector<std::wstring> all;
        if (fresh) { all = {STICK, GALAXY, IPHONE}; if (fault(L"two")) all.push_back(IPAD); }
        if (!ids) { *c = all.size(); return S_OK; }
        DWORD k = 0; while (k < *c && k < all.size()) { ids[k] = dup(all[k]); k++; }
        *c = k; return S_OK;
    }
    HRESULT STDMETHODCALLTYPE RefreshDeviceList() override { fresh = true; return S_OK; }
    HRESULT say(const std::wstring &s, WCHAR *out, DWORD *c) {
        DWORD need = s.size() + 1;
        if (!out) { *c = need; return S_OK; }
        if (*c < need) { *c = need; return HRESULT_FROM_WIN32(ERROR_INSUFFICIENT_BUFFER); }
        memcpy(out, s.c_str(), need * 2); *c = need; return S_OK;
    }
    HRESULT STDMETHODCALLTYPE GetDeviceFriendlyName(LPCWSTR, WCHAR *out, DWORD *c) override { return say(L"Apple iPhone", out, c); }
    HRESULT STDMETHODCALLTYPE GetDeviceDescription(LPCWSTR, WCHAR *out, DWORD *c) override { return say(L"Apple iPhone", out, c); }
    HRESULT STDMETHODCALLTYPE GetDeviceManufacturer(LPCWSTR id, WCHAR *out, DWORD *c) override { return say(!wcscmp(id, GALAXY) ? L"Samsung Electronics Co., Ltd." : L"Apple Inc.", out, c); }
    HRESULT STDMETHODCALLTYPE GetDeviceProperty(LPCWSTR, LPCWSTR, BYTE *, DWORD *, DWORD *) override NO
    HRESULT STDMETHODCALLTYPE GetPrivateDevices(LPWSTR *, DWORD *) override NO
};

struct Factory : IClassFactory {
    CLSID c;
    explicit Factory(REFCLSID id) : c(id) {}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID id, void **out) override { if (id == IID_IUnknown || id == IID_IClassFactory) { *out = this; return S_OK; } *out = nullptr; return E_NOINTERFACE; }
    ULONG STDMETHODCALLTYPE AddRef() override { return 2; }
    ULONG STDMETHODCALLTYPE Release() override { return 1; }
    HRESULT STDMETHODCALLTYPE CreateInstance(IUnknown *outer, REFIID id, void **out) override {
        if (outer) return CLASS_E_NOAGGREGATION;
        IUnknown *u = c == CLS_Manager ? (IUnknown *)new Manager : c == CLS_Values ? (IUnknown *)new Values : c == CLS_Keys ? (IUnknown *)new Keys : c == CLS_List ? (IUnknown *)new List : (IUnknown *)new Device;
        HRESULT hr = u->QueryInterface(id, out); u->Release(); return hr;
    }
    HRESULT STDMETHODCALLTYPE LockServer(BOOL) override { return S_OK; }
};

extern "C" __declspec(dllexport) HRESULT install() {
    for (const CLSID *c : {&CLS_Manager, &CLS_DeviceFTM, &CLS_Values, &CLS_Keys, &CLS_List}) {
        DWORD cookie = 0; HRESULT hr = CoRegisterClassObject(*c, new Factory(*c), CLSCTX_INPROC_SERVER, REGCLS_MULTIPLEUSE, &cookie);
        if (FAILED(hr)) return hr;
    }
    return S_OK;
}
extern "C" __declspec(dllexport) void forget() { paths.clear(); }
extern "C" __declspec(dllexport) long live_objects() { return live; }
