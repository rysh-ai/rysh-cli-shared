// SPDX-License-Identifier: Apache-2.0

package knowledge

import "embed"

// The open-source build embeds no pack (KP-1): knowledgeFS is empty, the
// knowledge base is empty and every tool answers that the pack is not there.
var knowledgeFS embed.FS

const packsBuilt = false
