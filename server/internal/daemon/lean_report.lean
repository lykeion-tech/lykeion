import Lean
open Lean
def main : IO Unit := do
  initSearchPath (← findSysroot)
  let env ← importModules #[{ module := `Check }] {}
  let some idx := env.getModuleIdx? `Check | throw <| IO.userError "no module"
  for name in env.header.moduleData[idx]!.constNames do
    if name.isInternalDetail then continue
    let some r := declRangeExt.find? env name | continue
    let (axs, _) ← (collectAxioms name : CoreM (Array Name)).toIO { fileName := "", fileMap := default } { env }
    let doc ← findDocString? env name
    IO.println (Json.mkObj [("name", toJson name.toString), ("doc", toJson (doc.getD "")),
      ("first", toJson r.range.pos.line), ("last", toJson r.range.endPos.line),
      ("axioms", toJson (axs.map (·.toString)))]).compress
