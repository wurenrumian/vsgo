; Windows installer customizations for VSGO:
; - per-type Seti file icons for VSGO's file associations (mygo registers
;   each ProgID with a generic vsgo.exe icon first; this hook points
;   DefaultIcon at the icons installed under $INSTDIR\file-icons-seti);
; - add $INSTDIR to the user PATH so `vsgo <file>` works from a terminal.

!macro customInstall
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.md\DefaultIcon" "" '"$INSTDIR\file-icons-seti\markdown.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.markdown\DefaultIcon" "" '"$INSTDIR\file-icons-seti\markdown.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.mdx\DefaultIcon" "" '"$INSTDIR\file-icons-seti\markdown.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.txt\DefaultIcon" "" '"$INSTDIR\file-icons-seti\default.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.log\DefaultIcon" "" '"$INSTDIR\file-icons-seti\default.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.go\DefaultIcon" "" '"$INSTDIR\file-icons-seti\go2.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.mod\DefaultIcon" "" '"$INSTDIR\file-icons-seti\go2.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.sum\DefaultIcon" "" '"$INSTDIR\file-icons-seti\go2.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.js\DefaultIcon" "" '"$INSTDIR\file-icons-seti\javascript.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.mjs\DefaultIcon" "" '"$INSTDIR\file-icons-seti\javascript.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cjs\DefaultIcon" "" '"$INSTDIR\file-icons-seti\javascript.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.jsx\DefaultIcon" "" '"$INSTDIR\file-icons-seti\react.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.ts\DefaultIcon" "" '"$INSTDIR\file-icons-seti\typescript.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.tsx\DefaultIcon" "" '"$INSTDIR\file-icons-seti\react.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.json\DefaultIcon" "" '"$INSTDIR\file-icons-seti\json.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.jsonc\DefaultIcon" "" '"$INSTDIR\file-icons-seti\json.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.yaml\DefaultIcon" "" '"$INSTDIR\file-icons-seti\yml.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.yml\DefaultIcon" "" '"$INSTDIR\file-icons-seti\yml.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.toml\DefaultIcon" "" '"$INSTDIR\file-icons-seti\config.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.py\DefaultIcon" "" '"$INSTDIR\file-icons-seti\python.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.pyw\DefaultIcon" "" '"$INSTDIR\file-icons-seti\python.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.rs\DefaultIcon" "" '"$INSTDIR\file-icons-seti\rust.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.c\DefaultIcon" "" '"$INSTDIR\file-icons-seti\c.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.h\DefaultIcon" "" '"$INSTDIR\file-icons-seti\c_1.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cc\DefaultIcon" "" '"$INSTDIR\file-icons-seti\cpp.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cpp\DefaultIcon" "" '"$INSTDIR\file-icons-seti\cpp.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cxx\DefaultIcon" "" '"$INSTDIR\file-icons-seti\cpp.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.hpp\DefaultIcon" "" '"$INSTDIR\file-icons-seti\cpp_1.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.java\DefaultIcon" "" '"$INSTDIR\file-icons-seti\java.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cs\DefaultIcon" "" '"$INSTDIR\file-icons-seti\c-sharp.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.sh\DefaultIcon" "" '"$INSTDIR\file-icons-seti\shell.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.bash\DefaultIcon" "" '"$INSTDIR\file-icons-seti\shell.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.zsh\DefaultIcon" "" '"$INSTDIR\file-icons-seti\shell.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.ps1\DefaultIcon" "" '"$INSTDIR\file-icons-seti\powershell.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.psm1\DefaultIcon" "" '"$INSTDIR\file-icons-seti\powershell.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.html\DefaultIcon" "" '"$INSTDIR\file-icons-seti\html_3.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.htm\DefaultIcon" "" '"$INSTDIR\file-icons-seti\html_3.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.css\DefaultIcon" "" '"$INSTDIR\file-icons-seti\css.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.scss\DefaultIcon" "" '"$INSTDIR\file-icons-seti\sass.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.sass\DefaultIcon" "" '"$INSTDIR\file-icons-seti\sass.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.less\DefaultIcon" "" '"$INSTDIR\file-icons-seti\less.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.xml\DefaultIcon" "" '"$INSTDIR\file-icons-seti\xml.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.svg\DefaultIcon" "" '"$INSTDIR\file-icons-seti\svg.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.sql\DefaultIcon" "" '"$INSTDIR\file-icons-seti\db.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.lua\DefaultIcon" "" '"$INSTDIR\file-icons-seti\lua.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.rb\DefaultIcon" "" '"$INSTDIR\file-icons-seti\ruby.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.php\DefaultIcon" "" '"$INSTDIR\file-icons-seti\php.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.vue\DefaultIcon" "" '"$INSTDIR\file-icons-seti\vue.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.svelte\DefaultIcon" "" '"$INSTDIR\file-icons-seti\default.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.zig\DefaultIcon" "" '"$INSTDIR\file-icons-seti\default.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.ini\DefaultIcon" "" '"$INSTDIR\file-icons-seti\default.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.cfg\DefaultIcon" "" '"$INSTDIR\file-icons-seti\config.ico",0'
  WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.conf\DefaultIcon" "" '"$INSTDIR\file-icons-seti\config.ico",0'
  nsExec::ExecToStack '"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\set-user-path.ps1" add "$INSTDIR"'
  Pop $0
  Pop $1
!macroend

!macro customUnInstallBefore
  nsExec::ExecToStack '"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\set-user-path.ps1" remove "$INSTDIR"'
  Pop $0
  Pop $1
!macroend
