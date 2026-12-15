use super::*;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
pub enum SheetKey {
    Base(SheetId),
    Inserted(Id),
}

struct Event {
    id: Id,
    sheet: SheetId,
    effect: Effect,
}
enum Effect {
    Place(Option<SheetId>),
    Remove,
    Name(String),
}

pub(super) struct Sheets {
    base: usize,
    names: Vec<String>,
    pub(super) keys: Vec<SheetKey>,
    events: Vec<Event>,
}

fn unique(names: &[String], except: usize, name: &str) -> Result<String> {
    if name.is_empty()
        || name.encode_utf16().count() > 31
        || name.contains([':', '\\', '/', '?', '*', '[', ']'])
        || name.starts_with('\'')
        || name.ends_with('\'')
    {
        return Err(invalid("invalid sheet name"));
    }
    let used = |s: &str| {
        names
            .iter()
            .enumerate()
            .any(|(i, n)| i != except && n.to_lowercase() == s.to_lowercase())
    };
    if !used(name) {
        return Ok(name.into());
    }
    for i in 2..=names.len() + 2 {
        let suffix = format!(" ({i})");
        let mut s = name.to_owned();
        while s.encode_utf16().count() + suffix.len() > 31 {
            s.pop();
        }
        s.push_str(&suffix);
        if !used(&s) {
            return Ok(s);
        }
    }
    Err(invalid("cannot allocate sheet name"))
}

impl Sheets {
    pub(super) fn new(book: &Workbook) -> Self {
        let base = book.sheet_count();
        Self {
            base,
            names: book.model().sheets.iter().map(|s| s.name.clone()).collect(),
            keys: (0..base)
                .map(|i| SheetKey::Base(SheetId(i as u32)))
                .collect(),
            events: vec![],
        }
    }

    fn order(&self, seen: &StateVector) -> Vec<SheetId> {
        let mut order: Vec<_> = (0..self.base).map(|i| SheetId(i as u32)).collect();
        let mut deleted = BTreeSet::new();
        for e in self.events.iter().filter(|e| seen.contains(e.id)) {
            match e.effect {
                Effect::Place(anchor) => {
                    order.retain(|s| *s != e.sheet);
                    let index = order
                        .iter()
                        .position(|s| Some(*s) == anchor)
                        .unwrap_or(order.len());
                    order.insert(index, e.sheet);
                }
                Effect::Remove => {
                    if order.len() > deleted.len() + 1 {
                        deleted.insert(e.sheet);
                    }
                }
                Effect::Name(_) => {}
            }
        }
        order.retain(|s| !deleted.contains(s));
        order
    }

    pub(super) fn index(&self, seen: &StateVector, name: &str) -> Result<SheetId> {
        let names = self.names_at(seen)?;
        let i = self
            .order(seen)
            .iter()
            .position(|s| names[s.0 as usize] == name)
            .ok_or_else(|| invalid("unknown worksheet in author's view"))?;
        Ok(SheetId(i as u32))
    }

    pub(super) fn bind(&mut self, record: &mut Record) -> Result<()> {
        let index = record.sheet.0 as usize;
        if self.events.is_empty()
            && !matches!(
                record.change,
                Change::AddSheet { .. }
                    | Change::MoveSheet { .. }
                    | Change::DeleteSheet
                    | Change::RenameSheet { .. }
            )
        {
            return if index < self.base {
                Ok(())
            } else {
                Err(Error::SheetOutOfRange(record.sheet))
            };
        }
        let mut order = self.order(&record.seen);
        let id = record.id;
        let effect = if let Change::AddSheet { name } = &record.change {
            if index > order.len() {
                return Err(Error::SheetOutOfRange(record.sheet));
            }
            record.sheet = SheetId(self.keys.len() as u32);
            self.keys.push(SheetKey::Inserted(id));
            self.names.push(name.clone());
            Effect::Place(order.get(index).copied())
        } else {
            record.sheet = *order
                .get(index)
                .ok_or(Error::SheetOutOfRange(record.sheet))?;
            match &record.change {
                Change::MoveSheet { to } => {
                    order.remove(index);
                    if *to as usize > order.len() {
                        return Err(invalid("invalid sheet destination"));
                    }
                    Effect::Place(order.get(*to as usize).copied())
                }
                Change::DeleteSheet => {
                    if order.len() == 1 {
                        return Err(invalid("cannot delete last sheet"));
                    }
                    Effect::Remove
                }
                Change::RenameSheet { name } => Effect::Name(name.clone()),
                _ => return Ok(()),
            }
        };
        self.events.push(Event {
            id,
            sheet: record.sheet,
            effect,
        });
        Ok(())
    }

    fn names_at(&self, seen: &StateVector) -> Result<Vec<String>> {
        let mut names = self.names[..self.base].to_vec();
        names.resize(self.keys.len(), String::new());
        for event in self.events.iter().filter(|e| seen.contains(e.id)) {
            let i = event.sheet.0 as usize;
            let requested = match &event.effect {
                Effect::Place(_) if self.keys[i] == SheetKey::Inserted(event.id) => &self.names[i],
                Effect::Name(name) => name,
                _ => continue,
            };
            names[i] = unique(&names, i, requested)?;
        }
        Ok(names)
    }

    pub(super) fn prepare(
        &self,
        book: &mut Workbook,
        vector: &StateVector,
        options: CalculationOptions,
    ) -> Result<Vec<String>> {
        let names = self.names_at(vector)?;
        let mut ops = vec![];
        let mut current = self.names[..self.base].to_vec();
        for (index, name) in names.iter().enumerate().skip(self.base) {
            let name = unique(&current, index, name)?;
            ops.push(Op::AddSheet {
                index,
                name: name.clone(),
            });
            current.push(name);
        }
        ops.extend(rename_ops(&current, &names)?);
        if !ops.is_empty() {
            book.apply_ops(ops, options)?;
        }
        Ok(names)
    }

    pub(super) fn formula(
        &self,
        grid: &Grid,
        record: &Record,
        text: &str,
        names: &[String],
    ) -> Option<String> {
        let mut original = self.names_at(&record.seen).ok()?;
        let mut result = grid
            .difference(&record.seen)
            .iter()
            .try_fold(text.to_string(), |text, op| {
                xlsx_ops::remap_proposal_formula(&text, record.sheet, &original, op)
            })?;
        for op in rename_ops(&original, names).ok()? {
            result = xlsx_ops::remap_proposal_formula(&result, record.sheet, &original, &op)?;
            if let Op::RenameSheet { sheet, name } = op {
                original[sheet.0 as usize] = name
            }
        }
        Some(result)
    }

    pub(super) fn deleted(&self, vector: &StateVector) -> BTreeMap<SheetId, Id> {
        let order = self.order(vector);
        self.events
            .iter()
            .filter(|e| matches!(e.effect, Effect::Remove) && !order.contains(&e.sheet))
            .map(|e| (e.sheet, e.id))
            .collect()
    }

    pub(super) fn finish(
        self,
        book: &mut Workbook,
        vector: &StateVector,
        options: CalculationOptions,
    ) -> Result<Vec<SheetKey>> {
        let order = self.order(vector);
        let mut current: Vec<_> = (0..self.keys.len()).map(|i| SheetId(i as u32)).collect();
        let mut ops = vec![];
        for index in (0..current.len()).rev() {
            if !order.contains(&current[index]) {
                ops.push(Op::RemoveSheet { index });
                current.remove(index);
            }
        }
        for (to, s) in order.iter().enumerate() {
            let from = current
                .iter()
                .position(|i| i == s)
                .ok_or_else(|| invalid("unknown sheet"))?;
            if from != to {
                ops.push(Op::MoveSheet { from, to });
                current.remove(from);
                current.insert(to, *s);
            }
        }
        if !ops.is_empty() {
            book.apply_ops(ops, options)?;
        }
        Ok(order.iter().map(|s| self.keys[s.0 as usize]).collect())
    }

    pub(super) fn key(&self, sheet: SheetId) -> SheetKey {
        self.keys[sheet.0 as usize]
    }
}

fn rename_ops(from: &[String], to: &[String]) -> Result<Vec<Op>> {
    let mut names = from.to_vec();
    let mut ops = Vec::new();
    for (i, name) in to.iter().enumerate() {
        if from[i].is_empty() || from[i] == *name {
            continue;
        }
        if let Some(j) = names.iter().position(|s| s.eq_ignore_ascii_case(name))
            && j != i
        {
            let used: Vec<_> = names.iter().chain(to).cloned().collect();
            let tmp = unique(&used, usize::MAX, &format!("_sheet_{j}"))?;
            ops.push(Op::RenameSheet {
                sheet: SheetId(j as u32),
                name: tmp.clone(),
            });
            names[j] = tmp;
        }
        names[i] = name.clone();
        ops.push(Op::RenameSheet {
            sheet: SheetId(i as u32),
            name: name.clone(),
        });
    }
    Ok(ops)
}
