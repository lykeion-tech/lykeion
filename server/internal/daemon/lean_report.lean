import Lean
open Lean

/-- Prints a name with macro scopes, which `Name.toString` leaves unescaped, so
that the exporter can read it back. -/
def spell : Name → String
  | .anonymous => ""
  | .str .anonymous s => part s
  | .num .anonymous n => toString n
  | .str p s => spell p ++ "." ++ part s
  | .num p n => spell p ++ "." ++ toString n
where part (s : String) := (Name.mkSimple s).toString

def main : IO Unit := do
  initSearchPath (← findSysroot)
  let env ← importModules #[{ module := `Check }] {}
  -- Without the core library a file can declare its own False and propext.
  unless env.header.moduleNames.contains `Init do IO.Process.exit 3
  let some idx := env.getModuleIdx? `Check | throw <| IO.userError "no module"
  for name in env.header.moduleData[idx]!.constNames do
    let (axs, _) ← (collectAxioms name : CoreM (Array Name)).toIO { fileName := "", fileMap := default } { env }
    let user := (privateToUserName? name).getD name
    let range := declRangeExt.find? env name
    -- What Lean generates has no source position, and is left out unless it rests
    -- on more than Lean's own axioms. A name never decides: a file picks its own.
    -- Two things are neither listed nor judged: an example, of which Lean keeps no
    -- constant, and a constant that a file's code adds without a position, unless
    -- something listed uses it.
    if range.isNone && axs.all [``propext, ``Quot.sound, ``Classical.choice].contains then continue
    let doc ← findDocString? env name
    let printed := if name.hasMacroScopes then spell name else name.toString
    -- The exporter takes names as arguments: it skips one that looks like an
    -- option, and can read another as a different name. NUL ends an argument.
    let exportable := !printed.startsWith "--" && !printed.contains '\x00' && Syntax.decodeNameLit ("`" ++ printed) == some name
    IO.println (Json.mkObj [("name", toJson printed), ("user", toJson user.toString), ("doc", toJson (doc.getD "")),
      ("first", toJson ((range.map (·.range.pos.line)).getD 0)), ("last", toJson ((range.map (·.range.endPos.line)).getD 0)),
      ("exportable", toJson exportable),
      ("unplaced", toJson range.isNone),
      ("unsafe", toJson ((env.find? name).any (·.isUnsafe))),
      ("axioms", toJson (axs.map (·.toString)))]).compress
