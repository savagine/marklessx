# Comparison

These projects overlap with MarklessX and are worth knowing. Checked in December 2026 against the revisions below; please open an issue if something is out of date.

| | MarklessX | [AntiAIMark](https://github.com/n0bele/AntiAIMark) `25125d5` | [MarkMyAss](https://github.com/bens777/MarkMyAss) `387a243` | [unmark-web](https://github.com/ivanusto/unmark-web) `cb4427f` | [aicheck](https://github.com/MatrixA/aicheck) `407b055` |
| --- | --- | --- | --- | --- | --- |
| Language | Go | Go | Python | JavaScript | Rust |
| License | MIT | MIT | MIT | MIT | AGPL-3.0 |
| Removes marks | Yes | Yes | Yes | Yes | No, detects |
| External tools | None | exiftool and qpdf for PDF | None required | Python server for PDF, Office and EPUB | None |
| Cleans camera raw, Matroska and Ogg | Yes | No | No | No | No |
| Checks C2PA signatures | Yes, without a trust list | No | No, optional presence check with c2patool | No | Yes, with trust levels |
| Rewrites text or pixels against watermarks | No, by choice | Text, with a language model | Pixels | Text, with a language model | No |

Reasons to choose something else: aicheck focuses on *detecting* AI content and checks C2PA signers against trust lists. unmark-web can test text for statistical watermarks when you have the key. MarkMyAss and AntiAIMark can rewrite content, which MarklessX does not do.

## Measurements

57 files: 46 published samples from image, video and audio generators, and 11 documents and photos with planted data. Four-core virtual machine, one process per file.

| | MarklessX | AntiAIMark `25125d5`, without exiftool |
| --- | --- | --- |
| Time, one process per file | 0.9 s | 4.8 s |
| Time, one process for all | 0.2 s | |
| MP4 files whose video still decodes to the same frames | 10 of 10 | 5 of 10 |
| Photo location removed from the photo inside a DOCX, PPTX or PDF | Yes | No |

The five damaged videos have their index before the media. Removing data in front of the media without updating the index makes it point to the wrong place. The samples belong to other projects and are not included here. MarklessX's own tests repeat the same checks on files that are.
