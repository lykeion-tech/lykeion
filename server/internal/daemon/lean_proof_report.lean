import Lean
open Lean

/- Reports on the compiled files of a proof. They are loaded as data: none of
their code runs, and nothing is printed with their notation or namespaces. -/

def axiomsOf (env : Environment) (name : Name) : IO (Array Name) := do
  let (axs, _) ← (collectAxioms name : CoreM (Array Name)).toIO { fileName := "", fileMap := default } { env }
  return axs

/-- `module` alone, without running any of its initializers. -/
def load (module : Name) : IO (Environment × ModuleIdx) := do
  let env ← importModules #[{ module }] {}
  let some idx := env.getModuleIdx? module | throw <| IO.userError "no module"
  return (env, idx)

/-- What names.json asks about a statement: which of `opens` are namespaces in it,
and what the theorems `close` say, in the Mathlib modules `imports`. -/
structure Names where
  imports : Array String
  opens : Array String
  close : Array String
  deriving FromJson

/-- What the approval of a statement rests on. -/
unsafe def statement : IO Unit := do
  let names : Names ← IO.ofExcept (Json.parse (← IO.FS.readFile "names.json") >>= fromJson?)
  let (env, idx) ← load `Statement
  let mut axs : NameSet := {}
  for name in env.header.moduleData[idx]!.constNames do
    axs := (← axiomsOf env name).foldl (·.insert ·) axs
  let isProp := match env.find? `Statement with
    | some (.defnInfo v) => v.levelParams.isEmpty && v.type == .sort .zero
    | _ => false
  -- The namespaces that each file declares into, for the files that have any.
  let namespaces := env.header.moduleData.map fun mod => mod.entries.find? fun (ext, _) =>
    (privateToUserName? ext).getD ext == `Lean.namespacesExt
  unless namespaces.any (·.isSome) do throw <| IO.userError "no lists of namespaces"
  let added : Array Name := unsafeCast (namespaces[idx.toNat]!.elim #[] (·.2))
  let mut found : Array Json := #[]
  let mut unknown : Array String := #[]
  unless names.close.isEmpty do
    -- Only Mathlib's code runs, which its notation needs. The statement isn't loaded.
    enableInitializersExecution
    let env ← importModules (loadExts := true) (#[{ module := `Init }] ++ names.imports.map ({ module := ·.toName })) {}
    for name in names.close do
      match env.find? name.toName with
      | some (.thmInfo v) =>
        let (type, _) ← (Meta.MetaM.run' (Meta.ppExpr v.type)).toIO { fileName := "", fileMap := default } { env }
        found := found.push <| Json.mkObj [("name", v.name.toString), ("statement", type.pretty)]
      | _ => unknown := unknown.push name
  IO.println (Json.mkObj [("prop", isProp), ("axioms", toJson (axs.toArray.map (·.toString))),
    ("namespaces", toJson (names.opens.filter (added.contains ·.toName))),
    ("close", .arr found), ("unknown", toJson unknown)]).compress

/-- `name` spelled so that no other name reads the same: a dot inside a part and
a number, which only Lean's own names have, get a \ before them. usedTheorems in
proof_check.go spells the names of an export in this way too. -/
def key : Name → String
  | .anonymous => ""
  | .str .anonymous s => part s
  | .num .anonymous n => s!"\\#{n}"
  | .str p s => key p ++ "." ++ part s
  | .num p n => s!"{key p}.\\#{n}"
where part (s : String) := (s.replace "\\" "\\\\").replace "." "\\."

/-- `seen` and all that `name` rests on, or nothing if that includes an axiom
other than Lean's own three. What is in `seen` is not looked at again. -/
def sound? (env : Environment) (seen : NameHashSet) (name : Name) : Option NameHashSet := Id.run do
  let mut seen := seen
  let mut next := #[name]
  while !next.isEmpty do
    let name := next.back!
    next := next.pop
    if seen.contains name then continue
    seen := seen.insert name
    let some info := env.find? name | return none
    if info matches .axiomInfo _ && ![``propext, ``Quot.sound, ``Classical.choice].contains name then return none
    next := info.getUsedConstantsAsSet.foldl (·.push ·) next
  return some seen

/-- What `Lykeion.result` states, and the commented theorems beside it. -/
def solution : IO Unit := do
  let (env, idx) ← load `Solution
  let states : String := match env.find? `Lykeion.result with
    | some (.thmInfo v) =>
      let type := v.type.consumeMData
      if !v.levelParams.isEmpty then ""
      else if type.isConstOf `Statement then "proved"
      else if type.isAppOfArity ``Not 1 && type.appArg!.consumeMData.isConstOf `Statement then "disproved"
      else ""
    | _ => ""
  let mut axs := #[]
  unless states.isEmpty do axs ← axiomsOf env `Lykeion.result
  IO.println (Json.mkObj [("states", states), ("axioms", toJson (axs.map (·.toString)))]).compress
  let mut seen : NameHashSet := {}
  for name in env.header.moduleData[idx]!.constNames do
    let some (.thmInfo _) := env.find? name | continue
    let some doc ← findDocString? env name | continue
    let some range := declRangeExt.find? env name | continue
    let rests := sound? env seen name
    seen := rests.getD seen
    IO.println (Json.mkObj [("key", key name), ("name", toJson (((privateToUserName? name).getD name).toString (escape := false))),
      ("doc", toJson doc), ("first", toJson range.range.pos.line), ("last", toJson range.range.endPos.line),
      ("done", rests.isSome)]).compress

unsafe def main (args : List String) : IO Unit := do
  initSearchPath (← findSysroot)
  if args == ["statement"] then statement else solution
