using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;
using System.Threading.Tasks;

[ComVisible(true), Guid("3D8B0590-F691-11D2-8EA9-006097DF5BD4"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IDataObjectAsyncCapability {
    [PreserveSig] int SetAsyncMode([MarshalAs(UnmanagedType.Bool)] bool enabled);
    [PreserveSig] int GetAsyncMode(out int enabled);
    [PreserveSig] int StartOperation(IntPtr reserved);
    [PreserveSig] int InOperation(out int running);
    [PreserveSig] int EndOperation(int result, IntPtr reserved, uint effects);
}

[ComVisible(true), ClassInterface(ClassInterfaceType.None)]
public sealed class VirtualFileDrop : IDataObject, IDataObjectAsyncCapability {
    internal sealed class Item {
        public string Name;
        public bool Directory;
        public long Size;
        public int Slot;
        public string RelativePath;
    }

    const int NotImplemented = unchecked((int)0x80004001);
    const int Pending = unchecked((int)0x8000000A);
    const int Failed = unchecked((int)0x80004005);
    const int AdviseNotSupported = unchecked((int)0x80040003);
    const int InvalidFormat = unchecked((int)0x80040064);
    const int InvalidIndex = unchecked((int)0x80040068);
    const int InvalidMedium = unchecked((int)0x80040069);
    const int InvalidAspect = unchecked((int)0x8004006B);
    const int SameFormat = 0x00040130;

    const int MaxPath = 260;
    const int HoverMetadataWait = 350; // ms
    const uint DescriptorAttributes = 0x00000004;
    const uint DescriptorSize = 0x00000040;
    const uint DescriptorUnicode = 0x80000000;

    static readonly short DescriptorFormat = Register("FileGroupDescriptorW");
    static readonly short ContentsFormat = Register("FileContents");
    static readonly short PreferredEffectFormat = Register("Preferred DropEffect");
    static readonly short InDragLoopFormat = Register("InShellDragLoop");
    static readonly short WebFormat = Register("Chromium Web Custom MIME Data Format");
    // Shell feedback formats also used by Windows Forms. File data, the internal
    // WebView marker and InShellDragLoop remain under this source's control.
    static readonly short[] VisualFormats = {
        Register("DragContext"), Register("DragImageBits"), Register("DragSourceHelperFlags"),
        Register("DragWindow"), Register("DropDescription"), Register("IsShowingLayered"),
        Register("IsShowingText"), Register("DisableDragText"), Register("UsingDefaultDragImage")
    };

    readonly Task<Item[]> manifest;
    readonly Func<Item,string> filePath;
    readonly byte[] webDragFormat;
    // The native object manages STGMEDIUM ownership for as long as OLE holds
    // this virtual source, including asynchronous drops after DoDragDrop returns.
    readonly Lazy<IDataObject> visuals = new Lazy<IDataObject>(NativeClipboard.CreateShellDataObject);
    volatile bool committed;
    volatile bool asyncMode = true;
    volatile bool asyncRunning;

    [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)]
    struct FileDescriptor {
        public uint Flags;
        public Guid ClassId;
        public int Width, Height;
        public int X, Y;
        public uint Attributes;
        public System.Runtime.InteropServices.ComTypes.FILETIME Created, Accessed, Written;
        public uint SizeHigh, SizeLow;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=MaxPath)] public string Name;
    }

    [DllImport("user32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    static extern uint RegisterClipboardFormat(string name);
    [DllImport("kernel32.dll", SetLastError=true)]
    static extern IntPtr GlobalAlloc(uint flags, UIntPtr size);
    [DllImport("kernel32.dll", SetLastError=true)]
    static extern IntPtr GlobalLock(IntPtr handle);
    [DllImport("kernel32.dll")]
    static extern bool GlobalUnlock(IntPtr handle);
    [DllImport("kernel32.dll")]
    static extern IntPtr GlobalFree(IntPtr handle);
    [DllImport("shlwapi.dll", CharSet=CharSet.Unicode, ExactSpelling=true)]
    static extern int SHCreateStreamOnFileEx(string path, uint mode, uint attributes,
        [MarshalAs(UnmanagedType.Bool)] bool create, IntPtr template, out IntPtr stream);
    [DllImport("shell32.dll")]
    static extern int SHCreateStdEnumFmtEtc(uint count, [In] FORMATETC[] formats,
        [MarshalAs(UnmanagedType.Interface)] out IEnumFORMATETC enumerator);

    internal VirtualFileDrop(Task<Item[]> manifest, Func<Item,string> filePath, byte[] webDragFormat) {
        if (manifest == null) throw new ArgumentNullException("manifest");
        if (filePath == null) throw new ArgumentNullException("filePath");
        this.manifest = manifest;
        this.filePath = filePath;
        this.webDragFormat = webDragFormat != null && webDragFormat.Length != 0 ? (byte[])webDragFormat.Clone() : null;
    }

    internal bool HasCommitted { get { return committed; } }
    internal Func<bool> OfferFiles;
    internal void Commit() { committed = true; }

    static short Register(string name) {
        uint format = RegisterClipboardFormat(name);
        if (format == 0) throw new Win32Exception();
        return unchecked((short)format);
    }

    static FORMATETC Format(short id, TYMED medium) {
        return new FORMATETC { cfFormat = id, dwAspect = DVASPECT.DVASPECT_CONTENT, lindex = -1, tymed = medium };
    }

    static STGMEDIUM GlobalMemory(int size, Action<IntPtr> write) {
        IntPtr handle = GlobalAlloc(0x42, (UIntPtr)(uint)size); // GMEM_MOVEABLE | GMEM_ZEROINIT
        if (handle == IntPtr.Zero) throw new OutOfMemoryException();
        try {
            IntPtr address = GlobalLock(handle);
            if (address == IntPtr.Zero) throw new Win32Exception();
            try { write(address); }
            finally { GlobalUnlock(handle); }
            // ReleaseStgMedium frees this handle after the target finishes reading.
            return new STGMEDIUM { tymed = TYMED.TYMED_HGLOBAL, unionmember = handle };
        } catch {
            GlobalFree(handle);
            throw;
        }
    }

    static STGMEDIUM Describe(Item[] items) {
        int descriptorBytes = Marshal.SizeOf(typeof(FileDescriptor));
        return GlobalMemory(checked(sizeof(uint) + items.Length * descriptorBytes), address => {
            Marshal.WriteInt32(address, items.Length);
            address = IntPtr.Add(address, sizeof(uint));
            foreach (Item item in items) {
                if (item == null || String.IsNullOrEmpty(item.Name) || item.Name.Length >= MaxPath || item.Name.IndexOf('\0') >= 0)
                    throw new COMException("The virtual file name is invalid.", InvalidFormat);
                var descriptor = new FileDescriptor {
                    Flags = DescriptorAttributes | DescriptorUnicode,
                    Attributes = item.Directory ? 0x10u : 0x80u, // DIRECTORY or NORMAL
                    Name = item.Name
                };
                if (!item.Directory && item.Size >= 0) {
                    descriptor.Flags |= DescriptorSize;
                    descriptor.SizeHigh = (uint)(item.Size >> 32);
                    descriptor.SizeLow = unchecked((uint)item.Size);
                }
                Marshal.StructureToPtr(descriptor, address, false);
                address = IntPtr.Add(address, descriptorBytes);
            }
        });
    }

    Item[] ReadManifest() {
        try {
            Item[] items = manifest.GetAwaiter().GetResult();
            if (items != null && items.Length != 0) return items;
        } catch (Exception) {
            // A failed or cancelled manifest has no data to offer the target.
        }
        throw new COMException("The virtual file list is unavailable.", Failed);
    }

    STGMEDIUM OpenContents(int index) {
        if (!HasCommitted) throw new COMException("File contents are available after drop.", Pending);
        Item[] items = ReadManifest();
        if (index < 0 || index >= items.Length || items[index] == null || items[index].Directory)
            throw new COMException("The requested index has no file contents.", InvalidIndex);
        string path;
        try { path = filePath(items[index]); }
        catch (Exception) { throw new COMException("The file could not be prepared for the drop.", Failed); }
        if (String.IsNullOrEmpty(path)) throw new COMException("The file is unavailable.", Failed);
        IntPtr stream;
        // STGM_READ | STGM_SHARE_DENY_WRITE. Each successful call transfers its
        // own native stream reference to the target via ReleaseStgMedium.
        int result = SHCreateStreamOnFileEx(path, 0x20, 0, false, IntPtr.Zero, out stream);
        if (result < 0) throw new COMException("The file could not be opened for the drop.", result);
        if (stream == IntPtr.Zero) throw new COMException("The file stream is unavailable.", Failed);
        return new STGMEDIUM { tymed = TYMED.TYMED_ISTREAM, unionmember = stream };
    }

    int IDataObject.QueryGetData(ref FORMATETC format) {
        if (visuals.IsValueCreated && Array.IndexOf(VisualFormats, format.cfFormat) >= 0)
            return visuals.Value.QueryGetData(ref format);
        return CheckFormat(format);
    }

    int CheckFormat(FORMATETC format) {
        if (format.dwAspect != DVASPECT.DVASPECT_CONTENT) return InvalidAspect;
        Func<bool> offerFiles = OfferFiles;
        if ((format.cfFormat == DescriptorFormat || format.cfFormat == ContentsFormat) && offerFiles != null && !offerFiles())
            return InvalidFormat;
        if (format.cfFormat == ContentsFormat) {
            if ((format.tymed & TYMED.TYMED_ISTREAM) == 0) return InvalidMedium;
            if (format.lindex < -1) return InvalidIndex;
            // -1 probes the format as a whole. Individual files use descriptor indexes.
            if (format.lindex >= 0 && manifest.Status == TaskStatus.RanToCompletion) {
                Item[] items = manifest.Result;
                if (items == null || format.lindex >= items.Length || items[format.lindex] == null || items[format.lindex].Directory)
                    return InvalidIndex;
            }
            return 0;
        }
        if (format.cfFormat != DescriptorFormat && format.cfFormat != PreferredEffectFormat &&
            format.cfFormat != InDragLoopFormat && (format.cfFormat != WebFormat || webDragFormat == null))
            return InvalidFormat;
        if (format.lindex != -1) return InvalidIndex;
        return (format.tymed & TYMED.TYMED_HGLOBAL) == 0 ? InvalidMedium : 0;
    }

    void IDataObject.GetData(ref FORMATETC format, out STGMEDIUM medium) {
        if (visuals.IsValueCreated && Array.IndexOf(VisualFormats, format.cfFormat) >= 0) {
            visuals.Value.GetData(ref format, out medium);
            return;
        }
        medium = default(STGMEDIUM);
        Marshal.ThrowExceptionForHR(CheckFormat(format), new IntPtr(-1));
        if (format.cfFormat == ContentsFormat) medium = OpenContents(format.lindex);
        else if (format.cfFormat == DescriptorFormat) {
            // Some targets inspect descriptors on DragEnter. Bound the hover
            // callback even when a remote directory listing does not respond.
            if (!HasCommitted && !manifest.IsCompleted &&
                !((IAsyncResult)manifest).AsyncWaitHandle.WaitOne(HoverMetadataWait))
                throw new COMException("The remote file list is still being read.", Pending);
            medium = Describe(ReadManifest());
        }
        else if (format.cfFormat == WebFormat)
            medium = GlobalMemory(webDragFormat.Length, address => Marshal.Copy(webDragFormat, 0, address, webDragFormat.Length));
        else {
            int value = format.cfFormat == PreferredEffectFormat || !HasCommitted ? 1 : 0;
            medium = GlobalMemory(sizeof(uint), address => Marshal.WriteInt32(address, value));
        }
    }

    IEnumFORMATETC IDataObject.EnumFormatEtc(DATADIR direction) {
        if (direction != DATADIR.DATADIR_GET) throw new COMException(null, NotImplemented);
        var formats = new List<FORMATETC> {
            Format(DescriptorFormat, TYMED.TYMED_HGLOBAL), Format(ContentsFormat, TYMED.TYMED_ISTREAM),
            Format(PreferredEffectFormat, TYMED.TYMED_HGLOBAL), Format(InDragLoopFormat, TYMED.TYMED_HGLOBAL)
        };
        if (webDragFormat != null) formats.Add(Format(WebFormat, TYMED.TYMED_HGLOBAL));
        if (visuals.IsValueCreated) {
            foreach (short id in VisualFormats) {
                var visual = Format(id, TYMED.TYMED_HGLOBAL);
                if (visuals.Value.QueryGetData(ref visual) == 0) formats.Add(visual);
            }
        }
        IEnumFORMATETC enumerator;
        Marshal.ThrowExceptionForHR(SHCreateStdEnumFmtEtc((uint)formats.Count, formats.ToArray(), out enumerator));
        return enumerator;
    }

    int IDataObject.GetCanonicalFormatEtc(ref FORMATETC input, out FORMATETC output) {
        output = input;
        output.ptd = IntPtr.Zero;
        return SameFormat;
    }

    void IDataObject.GetDataHere(ref FORMATETC format, ref STGMEDIUM medium) {
        throw new COMException(null, NotImplemented);
    }

    void IDataObject.SetData(ref FORMATETC format, ref STGMEDIUM medium, bool release) {
        if (Array.IndexOf(VisualFormats, format.cfFormat) < 0) throw new COMException(null, NotImplemented);
        visuals.Value.SetData(ref format, ref medium, release);
    }

    int IDataObject.DAdvise(ref FORMATETC format, ADVF flags, IAdviseSink sink, out int connection) {
        connection = 0;
        return AdviseNotSupported;
    }

    void IDataObject.DUnadvise(int connection) { throw new COMException(null, AdviseNotSupported); }

    int IDataObject.EnumDAdvise(out IEnumSTATDATA enumerator) {
        enumerator = null;
        return AdviseNotSupported;
    }

    int IDataObjectAsyncCapability.SetAsyncMode(bool enabled) { asyncMode = enabled; return 0; }
    int IDataObjectAsyncCapability.GetAsyncMode(out int enabled) { enabled = asyncMode ? -1 : 0; return 0; }
    int IDataObjectAsyncCapability.StartOperation(IntPtr reserved) { asyncRunning = true; return 0; }
    int IDataObjectAsyncCapability.InOperation(out int running) { running = asyncRunning ? -1 : 0; return 0; }
    int IDataObjectAsyncCapability.EndOperation(int result, IntPtr reserved, uint effects) { asyncRunning = false; return 0; }
}
