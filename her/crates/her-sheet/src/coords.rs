//! Explicit conversions between 1-based `her_sheet::cellref` and 0-based `betteroffice_xlsx`.

use betteroffice_xlsx::{CellRange, CellRef as BoCellRef};

use crate::cellref::{CellRef, Rect};

pub fn to_bo_cell(cell: CellRef) -> BoCellRef {
    BoCellRef::new(cell.row.saturating_sub(1), cell.col.saturating_sub(1))
}

pub fn from_bo_cell(cell: BoCellRef) -> CellRef {
    CellRef::new(cell.row + 1, cell.col + 1)
}

pub fn to_bo_range(rect: Rect) -> CellRange {
    CellRange::new(to_bo_cell(rect.first), to_bo_cell(rect.last))
}

pub fn from_bo_range(range: CellRange) -> Rect {
    Rect {
        first: from_bo_cell(range.start),
        last: from_bo_cell(range.end),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn round_trip_one_based_and_zero_based() {
        let a1 = CellRef::parse("A1").unwrap();
        let bo = to_bo_cell(a1);
        assert_eq!((bo.row, bo.col), (0, 0));
        assert_eq!(from_bo_cell(bo), a1);

        let r = Rect::parse("B2:D10").unwrap();
        let br = to_bo_range(r);
        assert_eq!((br.start.row, br.start.col, br.end.row, br.end.col), (1, 1, 9, 3));
        assert_eq!(from_bo_range(br), r);
    }
}
