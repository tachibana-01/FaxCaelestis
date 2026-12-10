using System;
using System.Runtime.InteropServices;

internal static class ShellFolderPicker {
    const uint PickFolders = 0x20, ForceFileSystem = 0x40, PathMustExist = 0x800, NoChangeDir = 0x8;
    const uint FileSystemPath = 0x80058000; // SIGDN_FILESYSPATH
    const int Cancelled = unchecked((int)0x800704C7); // HRESULT_FROM_WIN32(ERROR_CANCELLED)

    internal static string Show(IntPtr owner) {
        var dialog = (IFileDialog)new FileOpenDialog();
        IShellItem folder = null;
        try {
            dialog.SetOptions(dialog.GetOptions() | PickFolders | ForceFileSystem | PathMustExist | NoChangeDir);
            dialog.SetTitle("选择文件夹");
            int result = dialog.Show(owner);
            if (result == Cancelled) return String.Empty;
            Marshal.ThrowExceptionForHR(result);
            folder = dialog.GetResult();
            return folder.GetDisplayName(FileSystemPath);
        } finally {
            if (folder != null) Marshal.ReleaseComObject(folder);
            Marshal.ReleaseComObject(dialog);
        }
    }

    [ComImport, Guid("DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7")]
    class FileOpenDialog { }

    // IFileDialog inherits IModalWindow. Keep the native slot order through GetResult.
    [ComImport, Guid("42F85136-DB7E-439C-85F1-E4075D135FC8"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IFileDialog {
        [PreserveSig] int Show(IntPtr owner);
        void SetFileTypes(uint count, IntPtr filters);
        void SetFileTypeIndex(uint index);
        uint GetFileTypeIndex();
        void Advise(IntPtr events, out uint cookie);
        void Unadvise(uint cookie);
        void SetOptions(uint options);
        uint GetOptions();
        void SetDefaultFolder(IShellItem folder);
        void SetFolder(IShellItem folder);
        IShellItem GetFolder();
        IShellItem GetCurrentSelection();
        void SetFileName([MarshalAs(UnmanagedType.LPWStr)] string name);
        [return: MarshalAs(UnmanagedType.LPWStr)] string GetFileName();
        void SetTitle([MarshalAs(UnmanagedType.LPWStr)] string title);
        void SetOkButtonLabel([MarshalAs(UnmanagedType.LPWStr)] string label);
        void SetFileNameLabel([MarshalAs(UnmanagedType.LPWStr)] string label);
        IShellItem GetResult();
    }

    [ComImport, Guid("43826D1E-E718-42EE-BC55-A1E261C37BFE"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IShellItem {
        void BindToHandler(IntPtr context, ref Guid handler, ref Guid iid, out IntPtr result);
        IShellItem GetParent();
        [return: MarshalAs(UnmanagedType.LPWStr)] string GetDisplayName(uint format);
    }
}
