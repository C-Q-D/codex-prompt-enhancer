using System;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;

public static class ReleaseIcon
{
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr BeginUpdateResource(string path, bool deleteExisting);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool UpdateResource(IntPtr handle, IntPtr type, IntPtr id, ushort language, byte[] bytes, uint size);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool EndUpdateResource(IntPtr handle, bool discard);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr LoadLibraryEx(string path, IntPtr file, uint flags);

    [DllImport("kernel32.dll")]
    private static extern bool FreeLibrary(IntPtr module);

    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr LoadIcon(IntPtr module, IntPtr name);

    // Wails v3.1.0 loads the title-bar icon with LoadIconW(module, 3).
    private const int WailsIconGroup = 3;

    public static void Embed(string executable, string icon)
    {
        using var source = File.OpenRead(icon);
        using var reader = new BinaryReader(source);
        int[] sizes = {16, 20, 24, 32, 40, 48, 64, 96, 128, 256};
        if (reader.ReadUInt16() != 0 || reader.ReadUInt16() != 1 || reader.ReadUInt16() != sizes.Length)
            throw new InvalidDataException("Expected the ten-size Star Feather ICO.");

        using var group = new MemoryStream();
        using var writer = new BinaryWriter(group);
        writer.Write((ushort)0);
        writer.Write((ushort)1);
        writer.Write((ushort)sizes.Length);

        var handle = BeginUpdateResource(executable, false);
        if (handle == IntPtr.Zero)
            throw new Win32Exception();

        void Put(int type, int id, byte[] bytes)
        {
            if (!UpdateResource(handle, (IntPtr)type, (IntPtr)id, 0, bytes, (uint)bytes.Length))
                throw new Win32Exception();
        }

        try
        {
            for (int i = 0; i < sizes.Length; ++i)
            {
                // Windows stores each image separately. A group entry replaces its ICO offset with a resource ID.
                source.Position = 6 + 16 * i;
                var entry = reader.ReadBytes(12);
                uint offset = reader.ReadUInt32();
                int length = BitConverter.ToInt32(entry, 8);
                byte size = unchecked((byte)sizes[i]); // 256 is encoded as 0.
                if (entry[0] != size || entry[1] != size || length <= 0 || (long)offset + length > source.Length)
                    throw new InvalidDataException("Invalid Star Feather ICO entry " + i);

                source.Position = offset;
                Put(3, i + 1, reader.ReadBytes(length)); // RT_ICON
                writer.Write(entry);
                writer.Write((ushort)(i + 1));
            }
            Put(14, WailsIconGroup, group.ToArray()); // RT_GROUP_ICON
        }
        catch
        {
            EndUpdateResource(handle, true);
            throw;
        }
        if (!EndUpdateResource(handle, false))
            throw new Win32Exception();

        // Check the same lookup Wails uses, without starting the application.
        const uint LoadLibraryAsDataFile = 2;
        var module = LoadLibraryEx(executable, IntPtr.Zero, LoadLibraryAsDataFile);
        if (module == IntPtr.Zero)
            throw new Win32Exception();
        try
        {
            if (LoadIcon(module, (IntPtr)WailsIconGroup) == IntPtr.Zero)
                throw new Win32Exception(Marshal.GetLastWin32Error(), "Cannot load the Wails window icon.");
        }
        finally
        {
            FreeLibrary(module);
        }
    }
}
