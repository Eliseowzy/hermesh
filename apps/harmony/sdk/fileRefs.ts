// File reference parsing, file view classification, and unified diff helpers,
// delegating directly to @hermesh/her-client & @hermesh/core/diff.

import {
  parseUnifiedDiff,
  groupChangedFiles,
  groupChangesByRepo,
  shouldHideChangeFootnote,
  type DiffFile,
  type DiffHunk,
  type DiffLine,
  type ChangedFileEntry,
  type ChangedDirGroup,
  type ChangedRepoGroup,
} from "@hermesh/core/diff";
import {
  fileOfCode,
  fileOfLink,
  fileView,
  isSessionImage,
  resolveDocPath,
  sameImagePath,
  sessionImageRef,
  type FileRef,
  type FileView,
} from "@hermesh/her-client";

export {
  parseUnifiedDiff,
  groupChangedFiles,
  groupChangesByRepo,
  shouldHideChangeFootnote,
  fileOfCode,
  fileOfLink,
  fileView,
  isSessionImage,
  resolveDocPath,
  sameImagePath,
  sessionImageRef,
  type DiffFile,
  type DiffHunk,
  type DiffLine,
  type ChangedFileEntry,
  type ChangedDirGroup,
  type ChangedRepoGroup,
  type FileRef,
  type FileView,
};
