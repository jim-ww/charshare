import { describe, expect, it } from "vitest";
import cases from "../../../../core/social/testdata/matches.json";
import { matchesQuery, nextTag, queryWords } from "./search.svelte";
import type { Character } from "$lib/types";

function char(name: string, tags: string[]): Character {
	return { name, tags } as Character;
}

describe("queryWords", () => {
	it("splits and lowercases on whitespace", () => {
		expect(queryWords("Fantasy  Female")).toEqual(["fantasy", "female"]);
	});

	it("returns an empty array for blank input", () => {
		expect(queryWords("   ")).toEqual([]);
	});
});

describe("matchesQuery", () => {
	it("matches the same characters as the core", () => {
		for (const { name, tags, words, matches } of cases) {
			expect([name, tags, words, matchesQuery(char(name, tags), words)]).toEqual([name, tags, words, matches]);
		}
	});
});

describe("nextTag", () => {
	it("looks for a tag, then leaves it out, then does neither", () => {
		let tags = new Set(["a", "b"]);
		tags = nextTag(tags, "a");
		expect([...tags]).toEqual(["-a", "b"]);
		tags = nextTag(tags, "a");
		expect([...tags]).toEqual(["b"]);
		expect([...nextTag(tags, "a")]).toEqual(["b", "a"]);
	});
});
