import Lean
open Lean
def main : IO Unit := do
  initSearchPath (← findSysroot)
  let env ← importModules #[{ module := `Check }] {}
  -- Without the core library a file can declare its own False and propext.
  unless env.header.moduleNames.contains `Init do IO.Process.exit 3
  let some idx := env.getModuleIdx? `Check | throw <| IO.userError "no module"
  for name in env.header.moduleData[idx]!.constNames do
    -- A private name is internal as a whole; its own part says what it is.
    let user := (privateToUserName? name).getD name
    if user.isInternalDetail then continue
    let some r := declRangeExt.find? env name | continue
    let (axs, _) ← (collectAxioms name : CoreM (Array Name)).toIO { fileName := "", fileMap := default } { env }
    let doc ← findDocString? env name
    IO.println (Json.mkObj [("name", toJson name.toString), ("user", toJson user.toString), ("doc", toJson (doc.getD "")),
      ("first", toJson r.range.pos.line), ("last", toJson r.range.endPos.line),
      ("axioms", toJson (axs.map (·.toString)))]).compress
