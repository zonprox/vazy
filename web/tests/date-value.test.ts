import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  epochToLocalDateTimeInput,
  formatLocalDateValue,
  localDateTimeInputToEpochSec,
  parseLocalDateTimeValue,
  parseLocalDateValue,
} from "../src/lib/date-value.ts";

describe("date-value helpers", () => {
  it("parses and formats valid local YYYY-MM-DD dates and rejects invalid calendar dates", () => {
    const valid = parseLocalDateValue("2026-12-25");
    assert.ok(valid);
    assert.equal(formatLocalDateValue(valid), "2026-12-25");

    assert.equal(parseLocalDateValue(""), undefined);
    assert.equal(parseLocalDateValue("2026-02-30"), undefined);
    assert.equal(parseLocalDateValue("25/12/2026"), undefined);
  });

  it("round-trips local YYYY-MM-DDTHH:mm datetimes and unix seconds cleanly", () => {
    const parsed = parseLocalDateTimeValue("2026-12-25T14:30");
    assert.ok(parsed);
    assert.equal(parsed.time, "14:30");

    const epochSec = localDateTimeInputToEpochSec("2026-12-25T14:30");
    assert.ok(epochSec > 0);
    assert.equal(epochToLocalDateTimeInput(epochSec), "2026-12-25T14:30");
    assert.equal(epochToLocalDateTimeInput(epochSec * 1000), "2026-12-25T14:30");

    assert.equal(parseLocalDateTimeValue("2026-12-25T25:00"), undefined);
    assert.equal(localDateTimeInputToEpochSec(""), 0);
    assert.equal(epochToLocalDateTimeInput(0), "");
  });
});
