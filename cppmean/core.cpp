#include "core.hpp"

namespace core {

namespace {

// 单条记录值数上限。测试约束：9 合法、2313 越界，取 1024。
constexpr std::size_t kMaxValues = 1024;

// 错误编号，见 README 规格节。
constexpr int kErrTooLong = 1;
constexpr int kErrChecksum = 2;
constexpr int kErrVersion = 3;
constexpr int kErrTruncated = 4;

// 上次 parse 的错误表；每次 parse 开始时清空，保证多次调用状态不串。
std::vector<int> g_errors;

// 读取 width 字节的大端无符号整数；data 处必须至少有 width 字节。
std::uint64_t read_be(const std::uint8_t* p, std::size_t width) {
  std::uint64_t v = 0;
  for (std::size_t i = 0; i < width; ++i) v = (v << 8) | p[i];
  return v;
}

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  g_errors.clear();
  std::vector<double> out;

  std::size_t pos = 0;
  while (pos < n) {
    const std::uint8_t ver = data[pos];

    // 版本号不支持：跳过这一个字节，后续记录继续解析。
    if (ver < 1 || ver > 3) {
      g_errors.push_back(kErrVersion);
      ++pos;
      continue;
    }

    const std::size_t lwidth = ver == 1 ? 1 : (ver == 2 ? 2 : 4);

    // 头字段（版本 + 长度）不完整：记录截断，无法重新同步，结束解析。
    if (n - pos < 1 + lwidth) {
      g_errors.push_back(kErrTruncated);
      break;
    }

    const std::uint64_t count = read_be(data + pos + 1, lwidth);

    // 长度超过上限：拒绝该记录，跳过整个头部后继续。
    if (count > kMaxValues) {
      g_errors.push_back(kErrTooLong);
      pos += 1 + lwidth;
      continue;
    }

    const std::uint64_t payload = count * 4;
    const std::uint64_t total = 1 + lwidth + payload + (ver == 3 ? 1 : 0);

    // 载荷或校验字节不完整：记录截断，结束解析。
    if (total > n - pos) {
      g_errors.push_back(kErrTruncated);
      break;
    }

    const std::uint8_t* body = data + pos + 1 + lwidth;

    // v3 校验：载荷全部字节之和 mod 256 与尾字节比较。
    if (ver == 3) {
      std::uint32_t s = 0;
      for (std::uint64_t i = 0; i < payload; ++i) s += body[i];
      if (static_cast<std::uint8_t>(s) != body[payload]) {
        g_errors.push_back(kErrChecksum);
        pos += total;  // 记录结构完整，整体跳过，继续解析后续记录。
        continue;
      }
    }

    // 逐元素累加（Neumaier 补偿求和，数值悬殊时抑制偏差放大），
    // 每条记录独立从零开始，切分位置不影响任何一条的结果。
    double sum = 0.0;
    double comp = 0.0;
    for (std::uint64_t i = 0; i < count; ++i) {
      const std::uint8_t* p = body + i * 4;
      const std::uint32_t v = static_cast<std::uint32_t>(p[0]) |
                              (static_cast<std::uint32_t>(p[1]) << 8) |
                              (static_cast<std::uint32_t>(p[2]) << 16) |
                              (static_cast<std::uint32_t>(p[3]) << 24);
      const double t = sum + static_cast<double>(v);
      if (sum >= static_cast<double>(v))
        comp += (sum - t) + static_cast<double>(v);
      else
        comp += (static_cast<double>(v) - t) + sum;
      sum = t;
    }
    out.push_back(count == 0 ? 0.0 : (sum + comp) / static_cast<double>(count));

    pos += total;
  }

  return out;
}

const std::vector<int>& errors() { return g_errors; }

}  // namespace core
