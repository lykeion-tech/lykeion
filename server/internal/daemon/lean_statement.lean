import Lean
open Lean Parser Elab

/- Lists the commands of source.txt, a file whose author may be hostile, or says
why it may not be used. Only Mathlib is loaded. The file is parsed; of its
commands only namespace, section, end and open are carried out, because they
decide how the rest parses. -/

def say (fields : List (String × Json)) : IO Unit := IO.println (Json.mkObj fields).compress

def refuse (line : Nat) (why : String) : IO Unit := say [("line", line), ("refused", why)]

def entry (kind name : String) (line : Nat) (stop : String.Pos.Raw) (doc := "") (also : List Name := []) : IO Unit :=
  say [("kind", kind), ("name", name), ("doc", doc), ("line", line), ("end", stop.byteIdx), ("also", toJson (also.map (·.toString)))]

/-- The first word of a command, for messages. -/
def firstWord (stx : Syntax) : String :=
  match stx.find? (fun | .atom .. | .ident .. => true | _ => false) with
  | some (.atom _ s) => s.trimAscii.toString
  | some (.ident _ _ n _) => n.toString
  | _ => "this"

/-- What the file may hold; anything else is refused. -/
def kindOf? (stx : Syntax) : Option String :=
  match stx.getKind with
  | ``Command.namespace => some "namespace"
  | ``Command.section => some "section"
  | ``Command.end => some "end"
  | ``Command.open => some "open"
  | ``Command.variable => some "variable"
  | ``Command.declaration => match stx[1].getKind with
    | ``Command.definition => some "def"
    | ``Command.abbrev => some "abbrev"
    | ``Command.inductive => some "inductive"
    | ``Command.instance => some "instance"
    | ``Command.theorem => some "theorem"
    | ``Command.structure => if stx[1][0].isOfKind ``Command.structureTk then some "structure" else none
    | _ => none
  | _ => none

/-- Words that run code or change options inside a term or tactic. They are
refused as plain names too: where the file's imports don't make a word special,
those of a file it is built with still may. -/
def words : List String := ["set_option", "unsafe", "run_tac", "run_conv", "run_cmd", "run_elab", "run_meta",
  "by_elab", "eval%", "include_str", "native_decide", "native", "bv_decide", "bv_decide?", "bv_check", "idbg",
  "leading_parser", "trailing_parser", "leading_parser:", "trailing_parser:", "from_lrat", "lrat_proof",
  "success_if_fail_with_msg", "plausible", "polyrith", "with_panel_widgets", "mk_rpc_widget%", "notation3",
  "reduceBool", "reduceNat", "ofReduceBool", "ofReduceNat", "trustCompiler"]

/-- The parts of a term or tactic that are refused by kind. Those of Mathlib
are plain names, since this program is built without it. -/
def kinds : List (Name × String) := [
  (``Term.open, "open … in"), (``Tactic.open, "open … in"),
  -- Lean evaluates the value, which can call the file's own definitions.
  (`Lean.Parser.Tactic.valConfigItem, "a tactic option with a value"),
  (`Lean.Parser.Tactic.config, "a tactic option with a value"),
  (`Lean.Parser.Tactic.trace, "trace"),
  (`Inclusion.inclusion, "inclusion"), (`Inclusion.inclusion?, "inclusion?"),
  (`Inclusion.dyadicInterval, "dyadic_interval"), (`Inclusion.dyadicInterval?, "dyadic_interval?"),
  (``Command.computedFields, "a computed field"), (`Lean.Parser.Command.contractDeclVal, "a contract")]

/-- In « » a name can hold spaces and look like another, or like other code. -/
def quoted := "A name in « »"

/-- The first thing in `stx` that may not be there. -/
partial def forbidden? (stx : Syntax) : Option (Syntax × String) :=
  match stx with
  | .missing => some (stx, "this")
  | .atom _ s =>
    let s := s.trimAscii.toString
    -- "@[" starts an attribute, "`(" a quotation; "#check" and "#search" are tools, "#[" is an array.
    if words.contains s || s.startsWith "@[" || s.startsWith "`(" || s.startsWith "``("
        || (s.startsWith "#" && ((s.drop 1).toString.front).isAlpha && !s.endsWith "[") then some (stx, s)
    else if s.startsWith "`" && s.contains '«' then some (stx, quoted)
    else none
  | .ident _ raw n _ =>
    if raw.toString.contains '«' then some (stx, quoted) else
    -- Where "eval%" is no word, it reads as eval and a remainder.
    let last := if raw.stopPos.get raw.str == '%' then n.getString! ++ "%" else ""
    (last :: n.components.map (·.toString (escape := false))).find? words.contains |>.map (stx, ·)
  | .node _ k args =>
    if k == ``Command.docComment then none
    else if stx.isAnyAntiquot then some (stx, "$")
    else if let some what := kinds.lookup k then some (stx, what)
    -- What aesop is told to add may be the file's own code.
    else if (k.toString.splitOn "tactic_clause").length > 1 then some (stx, "an option of aesop")
    else if k == ``Command.declModifiers then
      args.findSome? fun a => a.getArgs.findSome? fun m =>
        if [``Command.docComment, ``Command.noncomputable, ``Command.protected].contains m.getKind then none
        else some (m, firstWord m)
    else if k == ``Command.sectionHeader then
      args.findSome? fun a => if a.isNone || firstWord a == "noncomputable" then none else some (a, firstWord a)
    else args.findSome? forbidden?

def docText (stx : Syntax) : String :=
  match stx.getSubstring? (withLeading := false) (withTrailing := false) with
  | some s => ((s.toString.drop 3).dropEnd 2).toString
  | none => ""

/-- The namespaces that an open outside every namespace would open too if they
existed, as the file it is built with may make them. -/
def unopened (env : Environment) (before : List OpenDecl) (decl : Syntax) : List Name := Id.run do
  let mut opened := before.filterMap fun | .simple ns _ => some ns | _ => none
  let mut missing : NameSet := {}
  let ids := if decl.isOfKind ``Command.openSimple then decl[0].getArgs
    else if decl.isOfKind ``Command.openScoped then decl[1].getArgs else #[decl[0]]
  for id in ids do
    let id := id.getId.replacePrefix rootNamespace .anonymous
    let (found, others) := (id :: opened.map (· ++ id)).partition env.isNamespace
    missing := others.foldl (·.insert ·) missing
    if decl.isOfKind ``Command.openSimple then opened := (found ++ opened).eraseDups
  return missing.toList

/-- Carries out a namespace, section, end or open. -/
def carryOut (ictx : InputContext) (state : Command.State) (stx : Syntax) : IO Command.State := do
  let run := (Command.withInitQuotContext none (Command.elabCommand stx)).run
    { fileName := ictx.fileName, fileMap := ictx.fileMap, snap? := none, cancelTk? := none }
  match ← (run.run { state with messages := {} }).toBaseIO with
  | .ok (_, state) => return state
  | .error e => throw <| IO.userError (← e.toMessageData.toString)

partial def commands (ictx : InputContext) (pos : ModuleParserState) (state : Command.State) (declared := false) (left := 1000) : IO Unit := do
  let scope := state.scopes.head!
  let ctx := { env := state.env, options := scope.opts, currNamespace := scope.currNamespace, openDecls := scope.openDecls }
  let (stx, pos, problems) := parseCommand ictx ctx pos {}
  -- The parser goes on after an error with a guess, so nothing after it counts.
  if let some problem := problems.toList.head? then
    return ← refuse problem.pos.line ((← problem.data.toString).take 300).toString
  if stx.isOfKind ``Command.eoi then
    return ← say [("end", pos.pos.byteIdx)]
  let lineOf (stx : Syntax) := (ictx.fileMap.toPosition (stx.getPos?.getD pos.pos)).line
  if left == 0 then
    return ← refuse (lineOf stx) "The file holds more than 1,000 commands."
  let body := if stx.isOfKind ``Command.declaration then stx[1] else stx
  let line := lineOf body
  let some kind := kindOf? stx | do
    let what := if stx.isOfKind ``Command.in then "a command with in" else firstWord body
    refuse line s!"{what} is not allowed. The file may hold only import, namespace, section, end, open, variable, def, abbrev, structure, inductive, instance and theorem."
    commands ictx pos state declared (left - 1)
  let some stop := stx.getTailPos? | throw <| IO.userError "a command has no end"
  if let some (part, what) := forbidden? stx then
    refuse (lineOf (if part.getPos?.isSome then part else stx)) s!"{what} is not allowed."
    return ← commands ictx pos state declared (left - 1)
  if stx.isOfKind ``Command.variable then
    entry kind "" line stop
    return ← commands ictx pos state declared (left - 1)
  if stx.isOfKind ``Command.declaration then
    let id := (stx[1].find? (·.isOfKind ``Command.declId)).map (·[0].getId)
    let name := match id with
      | some id => if rootNamespace.isPrefixOf id then id.replacePrefix rootNamespace .anonymous else scope.currNamespace ++ id
      | none => .anonymous
    let text := if name.isAnonymous then "" else name.toString
    if text.utf8ByteSize > 1024 then
      return ← refuse line "The name is longer than 1,024 bytes."
    entry kind text line stop (docText stx[0][0])
    return ← commands ictx pos state true (left - 1)
  -- Names that the file declares are not known here, so after one, or inside a
  -- namespace, open could mean something else once the file is built.
  if stx.isOfKind ``Command.open && (declared || !scope.currNamespace.isAnonymous) then
    return ← refuse line "open is allowed only before the first declaration and outside every namespace."
  let also := if stx.isOfKind ``Command.open then unopened state.env scope.openDecls stx[1] else []
  let state ← carryOut ictx state stx
  let scope := state.scopes.head!
  if let some problem := state.messages.toList.find? (·.severity == .error) then
    return ← refuse line (← problem.data.toString)
  if scope.currNamespace.toString.utf8ByteSize > 1024 then
    return ← refuse line "The namespace's name is longer than 1,024 bytes."
  entry kind ((stx.find? (·.isIdent)).elim "" (·.getId.toString)) line stop (also := also)
  commands ictx pos state declared (left - 1)

unsafe def main (args : List String) : IO Unit := do
  let ictx := mkInputContext (← IO.FS.readFile "source.txt") "source.txt"
  let (header, pos, problems) ← parseHeader ictx
  if let some problem := problems.toList.head? then
    return ← refuse problem.pos.line (← problem.data.toString)
  let lineOf (stx : Syntax) := (ictx.fileMap.toPosition (stx.getPos?.getD 0)).line
  for i in [0, 1] do
    unless header.raw[i].isNone do
      return ← refuse (lineOf header.raw) s!"{firstWord header.raw[i]} is not allowed."
  initSearchPath (← findSysroot)
  let mut found : Array (Name × Syntax) := #[]
  for stx in header.raw[2].getArgs do
    let some mod := stx.getArgs.find? (·.isIdent) | throw <| IO.userError "an import has no name"
    unless stx.getArgs.all fun a => a.isNone || a.isIdent || a.getAtomVal.trimAscii.toString == "import" do
      return ← refuse (lineOf stx) "Only a plain import is allowed, without public, meta or all."
    let name := mod.getId
    unless name == `Statement && args == ["examples"] do
      if let some (_, what) := forbidden? mod then
        return ← refuse (lineOf stx) s!"{what} is not allowed."
      -- Lean turns a module's name into a path: only plain words can't lead elsewhere.
      unless name.getRoot == `Mathlib && name.components.all (·.toString (escape := false) |>.all fun c => c.isAlphanum || c == '_') do
        return ← refuse (lineOf stx) s!"{name} may not be imported, only Mathlib and its modules."
      let compiled ← findOLean name
      unless ← compiled.pathExists do
        if (← (← getSrcSearchPath).findModuleWithExt "lean" name).isSome then
          throw <| IO.userError s!"{compiled} is missing"
        return ← refuse (lineOf stx) s!"This Mathlib has no module {name}."
    found := found.push (name, stx)
  let imports := (Elab.headerToImports header).filter (·.module != `Statement)
  enableInitializersExecution
  let env ← importModules (loadExts := true) imports {}
  for (name, stx) in found do
    let some stop := stx.getTailPos? | throw <| IO.userError "an import has no end"
    entry "import" name.toString (lineOf stx) stop
  commands ictx pos (Command.mkState env)
