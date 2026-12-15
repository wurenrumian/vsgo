param(
  [Parameter(Position = 0, Mandatory = $true)]
  [ValidateSet('add', 'remove')]
  [string]$Action,
  [Parameter(Position = 1, Mandatory = $true)]
  [string]$Dir
)

$ErrorActionPreference = 'Stop'

function Normalize-PathEntry([string]$s) {
  if ($null -eq $s) { return '' }
  $t = $s.Trim()
  if ($t.Length -ge 2 -and $t.StartsWith('"') -and $t.EndsWith('"')) {
    $t = $t.Substring(1, $t.Length - 2)
  }
  return $t.TrimEnd('\')
}

$target = Normalize-PathEntry $Dir
if (-not $target) { throw 'empty directory' }

$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
if ($null -eq $key) { throw 'cannot open HKCU\Environment' }
try {
  $raw = $key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
  if ($null -eq $raw) { $raw = [string]$raw }
  if ($raw -isnot [string]) { $raw = [string]$raw }

  $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
  try {
    $currentKind = $key.GetValueKind('Path')
    if ($currentKind -eq [Microsoft.Win32.RegistryValueKind]::String -or
        $currentKind -eq [Microsoft.Win32.RegistryValueKind]::ExpandString) {
      $kind = $currentKind
    }
  } catch { }

  $new = $raw
  if ($Action -eq 'add') {
    $present = $false
    foreach ($part in ($raw -split ';')) {
      if ((Normalize-PathEntry $part) -ieq $target) { $present = $true; break }
    }
    if (-not $present) {
      if ([string]::IsNullOrEmpty($raw)) { $new = $target }
      elseif ($raw.EndsWith(';')) { $new = $raw + $target }
      else { $new = $raw + ';' + $target }
    }
  } else {
    $parts = $raw -split ';'
    $kept = New-Object 'System.Collections.Generic.List[string]'
    $removed = $false
    foreach ($part in $parts) {
      if ((Normalize-PathEntry $part) -ieq $target) { $removed = $true; continue }
      $kept.Add($part)
    }
    if ($removed) { $new = [string]::Join(';', $kept.ToArray()) }
  }

  if ($new -ne $raw) {
    $key.SetValue('Path', $new, $kind)
    try {
      Add-Type -Namespace Vsgo -Name NativeMethods -MemberDefinition @"
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
public static extern System.IntPtr SendMessageTimeout(System.IntPtr hWnd, uint Msg, System.IntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out System.IntPtr lpdwResult);
"@
      $result = [IntPtr]::Zero
      [Vsgo.NativeMethods]::SendMessageTimeout([IntPtr]0xffff, 0x001A, [IntPtr]::Zero, 'Environment', 2, 5000, [ref]$result) | Out-Null
    } catch { }
  }
} finally {
  $key.Close()
}
