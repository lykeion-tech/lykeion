import Lean
open Lean
def main : IO Unit := do
  initSearchPath (← findSysroot)
  let env ← importModules #[{ module := `Check }] {}
  -- Without the core library a file can declare its own False and propext.
  unless env.header.moduleNames.contains `Init do IO.Process.exit 3
  let some idx := env.getModuleIdx? `Check | throw <| IO.userError "no module"
  for name in env.header.moduleData[idx]!.constNames do
    let (axs, _) ← (collectAxioms name : CoreM (Array Name)).toIO { fileName := "", fileMap := default } { env }
    -- A private name is internal as a whole; its own part says what it is.
    let user := (privateToUserName? name).getD name
    let range := declRangeExt.find? env name
    -- What Lean generates is left out, unless it rests on more than Lean's own axioms.
    if (user.isInternalDetail || range.isNone) && axs.all [``propext, ``Quot.sound, ``Classical.choice].contains then continue
    let doc ← findDocString? env name
    let printed := name.toString
    -- The exporter takes names as arguments: it skips one that looks like an
    -- option, and can read another as a different name. NUL ends an argument.
    let exportable := !printed.startsWith "--" && !printed.contains '\x00' && Syntax.decodeNameLit ("`" ++ printed) == some name
    IO.println (Json.mkObj [("name", toJson printed), ("user", toJson user.toString), ("doc", toJson (doc.getD "")),
      ("first", toJson ((range.map (·.range.pos.line)).getD 0)), ("last", toJson ((range.map (·.range.endPos.line)).getD 0)),
      ("exportable", toJson exportable),
      ("unplaced", toJson range.isNone),
      ("unsafe", toJson ((env.find? name).any (·.isUnsafe))),
      ("axioms", toJson (axs.map (·.toString)))]).compress
