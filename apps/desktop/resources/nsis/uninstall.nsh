!include "x64.nsh"

; Updates run the old uninstaller silently, so only an interactive uninstall
; may offer to remove the "Lykeion" WSL distro. The answer defaults to No,
; which keeps the distro but stops it, so its daemon doesn't run on unseen.
!macro customUnInstall
  IfSilent lykeion_done
  ; The uninstaller is 32-bit; read the real System32 to find wsl.exe.
  ${DisableX64FSRedirection}
  MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Also remove Lykeion's Linux environment? This deletes local study environments and outputs stored there." /SD IDNO IDYES lykeion_remove
  nsExec::ExecToLog '"$SYSDIR\wsl.exe" --terminate Lykeion'
  Pop $0
  Goto lykeion_restore
  lykeion_remove:
  nsExec::ExecToLog '"$SYSDIR\wsl.exe" --unregister Lykeion'
  Pop $0
  DetailPrint "wsl.exe --unregister Lykeion exited with $0. If it is not 0, run that command yourself."
  lykeion_restore:
  ${EnableX64FSRedirection}
  lykeion_done:
!macroend
