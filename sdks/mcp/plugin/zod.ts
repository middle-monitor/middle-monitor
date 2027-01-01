// Stands in for zod in the Claude plugin build: only what tools.ts calls,
// so the plugin ships one readable file instead of 1.4 MB of dependencies.
type JsonSchema = Record<string, unknown>;

export class Field {
  constructor(
    readonly schema: JsonSchema,
    readonly required = true,
  ) {}

  private with(extra: JsonSchema): Field {
    return new Field({ ...this.schema, ...extra }, this.required);
  }

  optional = () => new Field(this.schema, false);
  describe = (description: string) => this.with({ description });
  int = () => this.with({ type: "integer" });
  min = (minimum: number) => this.with({ minimum });
  max = (maximum: number) => this.with({ maximum });

  problem(value: unknown): string | undefined {
    if (value === undefined) {
      return this.required ? "is required" : undefined;
    }
    const { type, minimum, maximum } = this.schema as { type: string; minimum?: number; maximum?: number };
    const valid = type === "integer" ? Number.isSafeInteger(value) : typeof value === type;
    if (!valid) {
      return `must be a ${type}`;
    }
    if (minimum !== undefined && (value as number) < minimum) {
      return `must be at least ${minimum}`;
    }
    if (maximum !== undefined && (value as number) > maximum) {
      return `must be at most ${maximum}`;
    }
    return undefined;
  }
}

export const z = {
  string: () => new Field({ type: "string" }),
  number: () => new Field({ type: "number" }),
  boolean: () => new Field({ type: "boolean" }),
};
