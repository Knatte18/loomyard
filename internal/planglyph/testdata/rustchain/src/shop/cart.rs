use std::fmt;

pub struct Cart {
    items: Vec<String>,
}

impl Cart {
    pub fn add(&mut self, item: &str) {
        self.items.push(item.to_string());
    }

    pub fn count(&self) -> usize {
        self.items.len()
    }

    #[deprecated(note = "clear")]
    pub fn clear(&mut self) {
        self.items.clear();
    }
}

impl fmt::Display for Cart {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        write!(f, "{} items", self.items.len())
    }
}

pub fn total(prices: &[u32]) -> u32 {
    prices.iter().sum()
}

#[macro_export]
macro_rules! cart_of {
    ($($item:expr),*) => {
        vec![$($item.to_string()),*]
    };
}
