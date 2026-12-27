use serde::Serialize;

/// Conservative input for command hosts that must preserve identifiers.
#[derive(Debug, PartialEq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum EditorInput<'a> {
    Formula(&'a str),
    Number(f64),
    Text(&'a str),
}

impl<'a> EditorInput<'a> {
    pub fn parse(input: &'a str) -> Self {
        if input.starts_with('=') {
            return Self::Formula(input);
        }
        if let Some(text) = input.strip_prefix('\'') {
            return Self::Text(text);
        }
        let unsigned = input.strip_prefix('-').unwrap_or(input);
        let (whole, fraction) = unsigned.split_once('.').unwrap_or((unsigned, ""));
        if !whole.is_empty()
            && (whole == "0" || !whole.starts_with('0'))
            && !unsigned.ends_with('.')
            && whole.len() + fraction.len() <= 15
            && whole
                .bytes()
                .chain(fraction.bytes())
                .all(|b| b.is_ascii_digit())
            && let Ok(value) = input.parse()
        {
            return Self::Number(value);
        }
        Self::Text(input)
    }
}

#[cfg(test)]
mod tests {
    use super::EditorInput::*;

    #[test]
    fn command_input_preserves_identifiers() {
        for s in [
            "0012",
            "1234567890123456",
            "1e3",
            "1.",
            ".2",
            " 3",
            "1.2.3",
            "",
        ] {
            assert_eq!(super::EditorInput::parse(s), Text(s));
        }
        assert_eq!(super::EditorInput::parse("'=A1"), Text("=A1"));
        assert_eq!(super::EditorInput::parse("=B2"), Formula("=B2"));
        assert_eq!(super::EditorInput::parse("-0.25"), Number(-0.25));
    }
}
