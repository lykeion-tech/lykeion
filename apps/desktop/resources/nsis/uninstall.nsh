!include "x64.nsh"

; Updates run the old uninstaller silently, so only an interactive uninstall
; may offer to remove the "Lykeion" WSL distro. The answer defaults to No.
!macro customUnInstall
  IfSilent lykeion_keep_distro
  MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Also remove Lykeion's Linux environment? This deletes local study environments and outputs stored there." /SD IDNO IDNO lykeion_keep_distro
  ; The uninstaller is 32-bit; read the real System32 to find wsl.exe.
  ${DisableX64FSRedirection}
  nsExec::ExecToLog '"$SYSDIR\wsl.exe" --unregister Lykeion'
  Pop $0
  ${EnableX64FSRedirection}
  lykeion_keep_distro:
!macroend
