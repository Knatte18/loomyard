export class Cart {
  private items: string[] = [];

  add(item: string): void {
    this.items.push(item);
  }

  count(): number {
    return this.items.length;
  }

  items$(): string[] {
    return this.items;
  }

  @logged("clear")
  clear(): void {
    this.items = [];
  }
}

export function total(prices: number[]): number {
  return prices.reduce((sum, price) => sum + price, 0);
}
